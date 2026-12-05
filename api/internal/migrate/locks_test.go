package migrate

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// The rule TestMigrationsLockTheirTablesFirst holds every migration from
// 0011 on to, read from the migration's text (api/CLAUDE.md, "A migration that
// changes policies ..."):
//
// A migration locks an existing table of gray when one of its top-level
// statements names it in CREATE, ALTER or DROP POLICY; ALTER TABLE; DROP
// TABLE, TRUNCATE or LOCK; CREATE INDEX; CREATE, ALTER or DROP TRIGGER;
// CREATE or DROP RULE; CLUSTER; as the table of an index DROP INDEX or
// ALTER INDEX names; or after REFERENCES in CREATE TABLE or ALTER TABLE.
// Each takes a lock that conflicts with a request's: ACCESS EXCLUSIVE, or
// SHARE or SHARE ROW EXCLUSIVE, which block its writes. A table the
// migration itself creates, earlier in the file, is not existing. Every
// such table must be named with its schema.
//
// A migration that changes a policy on an existing table, or locks two or
// more existing tables, must begin with the lock loop: SET LOCAL
// lock_timeout and SET LOCAL statement_timeout, in either order and
// nothing else, and then a DO block whose body has a LOOP, one LOCK TABLE
// ... IN ACCESS EXCLUSIVE MODE NOWAIT, an EXCEPTION WHEN lock_not_available
// handler, pg_sleep, a deadline read from clock_timestamp(), and RAISE
// lock_not_available; and that LOCK must name every table the migration
// locks. Taken one statement at a time instead, the locks queue: each one
// stalls every request behind it, and a request that holds one table while
// it waits for another deadlocks with the migration.

// nameRE is a table or index name, perhaps schema-qualified, each part
// perhaps quoted; identRE is one part.
const (
	identRE = `(?:"[^"]+"|[A-Za-z_][\w$]*)`
	nameRE  = identRE + `(?:\.` + identRE + `)?`
)

var (
	createTable = regexp.MustCompile(`(?is)^\s*CREATE\s+(?:UNLOGGED\s+)?TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?(` + nameRE + `)`)
	alterTable  = regexp.MustCompile(`(?is)^\s*ALTER\s+TABLE\s+(?:IF\s+EXISTS\s+)?(?:ONLY\s+)?(` + nameRE + `)`)
	createIndex = regexp.MustCompile(`(?is)^\s*CREATE\s+(?:UNIQUE\s+)?INDEX\s+(?:CONCURRENTLY\s+)?(?:IF\s+NOT\s+EXISTS\s+)?` +
		`(?:(` + identRE + `)\s+)?ON\s+(?:ONLY\s+)?(` + nameRE + `)`)
	policy  = regexp.MustCompile(`(?is)^\s*(?:CREATE|ALTER|DROP)\s+POLICY\s+(?:IF\s+EXISTS\s+)?` + identRE + `\s+ON\s+(` + nameRE + `)`)
	trigger = regexp.MustCompile(`(?is)^\s*(?:CREATE\s+(?:OR\s+REPLACE\s+)?(?:CONSTRAINT\s+)?TRIGGER|DROP\s+TRIGGER|ALTER\s+TRIGGER)\b.*?\bON\s+(` +
		nameRE + `)`)
	createRule = regexp.MustCompile(`(?is)^\s*CREATE\s+(?:OR\s+REPLACE\s+)?RULE\b.*?\bTO\s+(` + nameRE + `)`)
	dropRule   = regexp.MustCompile(`(?is)^\s*DROP\s+RULE\b.*?\bON\s+(` + nameRE + `)`)
	cluster    = regexp.MustCompile(`(?is)^\s*CLUSTER\s+(?:VERBOSE\s+)?(` + nameRE + `)`)
	// tableList and indexList are statements that name a list of tables or
	// indexes, which ends at the first keyword that follows it.
	tableList   = regexp.MustCompile(`(?is)^\s*(?:DROP\s+TABLE\s+(?:IF\s+EXISTS\s+)?|TRUNCATE\s+(?:TABLE\s+)?|LOCK\s+(?:TABLE\s+)?)(.*)`)
	indexList   = regexp.MustCompile(`(?is)^\s*(?:DROP\s+INDEX\s+(?:CONCURRENTLY\s+)?(?:IF\s+EXISTS\s+)?|ALTER\s+INDEX\s+(?:IF\s+EXISTS\s+)?)(.*)`)
	listEnd     = regexp.MustCompile(`(?is)\b(?:IN|CASCADE|RESTRICT|RESTART|CONTINUE|NOWAIT|RENAME|SET|RESET|ATTACH|DEPENDS|NO|ALTER)\b`)
	listName    = regexp.MustCompile(`(?i)` + nameRE)
	references  = regexp.MustCompile(`(?i)\bREFERENCES\s+(` + nameRE + `)`)
	setLocal    = regexp.MustCompile(`(?is)^\s*SET\s+LOCAL\s+(\w+)`)
	lockNowait  = regexp.MustCompile(`(?is)\bLOCK\s+(?:TABLE\s+)?(.+?)\s+IN\s+ACCESS\s+EXCLUSIVE\s+MODE\s+NOWAIT\b`)
	loopMarkers = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\bLOOP\b`),
		regexp.MustCompile(`(?is)\bEXCEPTION\s+WHEN\s+lock_not_available\s+THEN\b`),
		regexp.MustCompile(`(?i)\bpg_sleep\s*\(`),
		regexp.MustCompile(`(?i)\bclock_timestamp\s*\(\s*\)`),
		regexp.MustCompile(`(?i)\bRAISE\s+lock_not_available\b`),
	}
)

// lockProblems reports where stmts, one migration, breaks the rule above;
// indexTables maps each schema-qualified index the migrations create to its
// table.
func lockProblems(stmts []statement, indexTables map[string]string) []string {
	var problems []string
	created := map[string]bool{}
	locked := map[string]bool{}
	policies := false
	lock := func(raw string, isPolicy bool) {
		table := qualifiedName(raw)
		if !strings.Contains(table, ".") {
			problems = append(problems, fmt.Sprintf("a statement names %q without its schema: name it schema.table", raw))
			return
		}
		if !strings.HasPrefix(table, "gray.") || created[table] {
			return
		}
		locked[table] = true
		policies = policies || isPolicy
	}
	names := func(list string) []string {
		if end := listEnd.FindStringIndex(list); end != nil {
			list = list[:end[0]]
		}
		var out []string
		for _, n := range listName.FindAllString(list, -1) {
			if !strings.EqualFold(n, "ONLY") {
				out = append(out, n)
			}
		}
		return out
	}
	for _, s := range stmts {
		code := s.code
		if m := createTable.FindStringSubmatch(code); m != nil {
			created[qualifiedName(m[1])] = true
		}
		if createTable.MatchString(code) || alterTable.MatchString(code) {
			for _, m := range references.FindAllStringSubmatch(code, -1) {
				lock(m[1], false)
			}
		}
		for _, re := range []*regexp.Regexp{alterTable, trigger, createRule, dropRule, cluster} {
			if m := re.FindStringSubmatch(code); m != nil {
				lock(m[1], false)
			}
		}
		if m := createIndex.FindStringSubmatch(code); m != nil {
			lock(m[2], false)
		}
		if m := policy.FindStringSubmatch(code); m != nil {
			lock(m[1], true)
		}
		if m := tableList.FindStringSubmatch(code); m != nil {
			for _, n := range names(m[1]) {
				lock(n, false)
			}
		}
		if m := indexList.FindStringSubmatch(code); m != nil {
			for _, n := range names(m[1]) {
				index := qualifiedName(n)
				table, ok := indexTables[index]
				if !ok {
					problems = append(problems, fmt.Sprintf("cannot tell which table %s is on: create it in a migration "+
						"with CREATE INDEX, schema-qualifying the table", index))
					continue
				}
				lock(table, false)
			}
		}
	}
	if !policies && len(locked) < 2 {
		return problems
	}

	tables := slices.Sorted(func(yield func(string) bool) {
		for t := range locked {
			if !yield(t) {
				return
			}
		}
	})
	why := "it locks " + strings.Join(tables, ", ")
	if policies {
		why = "it changes a policy and locks " + strings.Join(tables, ", ")
	}
	looped, ok := lockLoop(stmts)
	if !ok {
		return append(problems, why+", so it must begin with the lock loop: SET LOCAL lock_timeout and SET LOCAL "+
			"statement_timeout, then a DO block that asks for all of them in one LOCK TABLE ... IN ACCESS EXCLUSIVE MODE "+
			"NOWAIT, again after lock_not_available until a deadline (pg_sleep, clock_timestamp()), and then raises "+
			"lock_not_available, as migration 0011's step 0 does")
	}
	for _, table := range tables {
		if !looped[table] {
			problems = append(problems, fmt.Sprintf("%s, but its lock loop does not lock %s", why, table))
		}
	}
	return problems
}

// lockLoop returns the tables the lock loop at the start of stmts locks,
// and whether stmts begins with one.
func lockLoop(stmts []statement) (map[string]bool, bool) {
	settings := map[string]bool{}
	i := 0
	for ; i < len(stmts); i++ {
		m := setLocal.FindStringSubmatch(stmts[i].code)
		if m == nil {
			break
		}
		settings[strings.ToLower(m[1])] = true
	}
	if !settings["lock_timeout"] || !settings["statement_timeout"] || i == len(stmts) ||
		stmts[i].head != "DO" || len(stmts[i].bodies) != 1 {
		return nil, false
	}
	// The body is read as code too, so that a comment or a string in it
	// cannot stand for the loop.
	inner, ok := splitStatements(stmts[i].bodies[0])
	if !ok {
		return nil, false
	}
	var body strings.Builder
	for _, s := range inner {
		body.WriteString(s.code + ";")
	}
	for _, re := range loopMarkers {
		if !re.MatchString(body.String()) {
			return nil, false
		}
	}
	locks := lockNowait.FindAllStringSubmatch(body.String(), -1)
	if len(locks) != 1 {
		return nil, false
	}
	tables := map[string]bool{}
	for _, n := range listName.FindAllString(locks[0][1], -1) {
		if !strings.EqualFold(n, "ONLY") {
			tables[qualifiedName(n)] = true
		}
	}
	return tables, true
}

// qualifiedName is name as Postgres reads it: each unquoted part folded to
// lower case, each quoted part as it is, joined by dots.
func qualifiedName(name string) string {
	var parts []string
	for _, p := range regexp.MustCompile(identRE).FindAllString(name, -1) {
		parts = append(parts, unquote(p))
	}
	return strings.Join(parts, ".")
}

// unquote is one part of a name as Postgres reads it.
func unquote(ident string) string {
	if strings.HasPrefix(ident, `"`) {
		return strings.Trim(ident, `"`)
	}
	return strings.ToLower(ident)
}
