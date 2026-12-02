// Package schemacheck inspects a database and reports every way its schema
// has become unsafe to serve from (spec 8). The server runs it at start-up,
// as the role it serves with, and refuses to boot on failure.
//
// Every rule reads the system catalogs with only the privileges gray_app
// already has, plus public.schema_migrations, which migration 0003 grants
// it.
package schemacheck

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Querier is satisfied by *pgxpool.Pool, *pgx.Conn and pgx.Tx.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Error lists every problem found, not just the first. Each problem starts
// with its rule's prefix (role:, rls:, view:, definer:, execute:,
// collation: or migration:) and names the object it is about.
type Error struct{ Problems []string }

func (e *Error) Error() string {
	return "schemacheck: the database is not safe to serve from:\n  " + strings.Join(e.Problems, "\n  ")
}

// Check returns nil when the database is safe to serve from as the role q is
// connected as, a *Error when a rule fails, or another error when a catalog
// query itself fails. wantVersion is migrate.LatestVersion().
func Check(ctx context.Context, q Querier, wantVersion uint) error {
	rules := []struct {
		name string
		run  func(context.Context, Querier) ([]string, error)
	}{
		{"role", checkRoles},
		{"rls", checkRLS},
		{"view", checkViews},
		{"definer", checkDefiners},
		{"execute", checkExecute},
		{"collation", checkCollation},
		{"migration", func(ctx context.Context, q Querier) ([]string, error) {
			return checkMigration(ctx, q, wantVersion)
		}},
	}
	var problems []string
	for _, rule := range rules {
		found, err := rule.run(ctx, q)
		if err != nil {
			return fmt.Errorf("schemacheck: %s rule: %w", rule.name, err)
		}
		problems = append(problems, found...)
	}
	if len(problems) > 0 {
		return &Error{Problems: problems}
	}
	return nil
}

const (
	viewsRole  = "gray_views"
	filterRole = "gray_filter"
)

// allowedDefiners are the only SECURITY DEFINER functions there may be
// outside the system schemas (spec 5.3), by schema, name and argument types
// as oidvectortypes formats them. Extensions' functions are not counted,
// except in gray and api.
var allowedDefiners = []string{
	"gray.create_project(text)",
	"gray.ensure_user(text, text, text)",
	"gray.is_project_member(uuid)",
}

// pinnedSearchPath is the search_path every SECURITY DEFINER function sets.
var pinnedSearchPath = []string{"gray", "pg_temp"}

// roleAttributes are the pg_roles attributes that none of the roles the role
// rule looks at may have. SUPERUSER and BYPASSRLS skip row-level security.
// REPLICATION lets a role read every table's changes through logical
// decoding, which row-level security does not cover. CREATEROLE and CREATEDB
// let it make roles and databases, which the server and the filters never
// need. The fields are matched to the query's columns by name, so each
// attribute is read from the column of the same name.
type roleAttributes struct {
	Super       bool `db:"rolsuper"`
	BypassRLS   bool `db:"rolbypassrls"`
	Replication bool `db:"rolreplication"`
	CreateRole  bool `db:"rolcreaterole"`
	CreateDB    bool `db:"rolcreatedb"`
}

// faults describes each attribute a has, in a fixed order.
func (a roleAttributes) faults() []string {
	var faults []string
	for _, f := range []struct {
		has  bool
		text string
	}{
		{a.Super, "is a superuser"},
		{a.BypassRLS, "has BYPASSRLS"},
		{a.Replication, "has REPLICATION"},
		{a.CreateRole, "has CREATEROLE"},
		{a.CreateDB, "has CREATEDB"},
	} {
		if f.has {
			faults = append(faults, f.text)
		}
	}
	return faults
}

// connectedRole is the pg_roles row of the role the check runs as, with the
// relations it owns and the roles it is a member of, other than gray_filter.
type connectedRole struct {
	Name string `db:"rolname"`
	roleAttributes
	Owned    []string `db:"owned"`
	MemberOf []string `db:"member_of"`
}

// weakRole is the pg_roles row of gray_views or gray_filter, with the roles
// it is a member of. Exists is false, and every attribute false, when the
// role is missing.
type weakRole struct {
	Name   string `db:"name"`
	Exists bool   `db:"role_exists"`
	roleAttributes
	CanLogin bool     `db:"rolcanlogin"`
	MemberOf []string `db:"member_of"`
}

// checkRoles reports, in one problem per role:
//   - the connected role when it has any of roleAttributes, owns any
//     relation, or is a member, directly or through other roles, of any role
//     but itself and gray_filter. A role it is a member of is one it could
//     SET ROLE to, escaping row-level security or becoming the views' owner;
//   - gray_views and gray_filter when either is missing, has any of
//     roleAttributes, can log in or is a member of any role, and gray_views
//     when it owns anything but views in gray and api.
//
// Other roles' membership of gray_views is not a problem: the migration owner
// must be able to SET ROLE gray_views to hand it the views.
func checkRoles(ctx context.Context, q Querier) ([]string, error) {
	connected, err := collect(ctx, q, pgx.RowToStructByName[connectedRole], `
		SELECT r.rolname, r.rolsuper, r.rolbypassrls, r.rolreplication,
		       r.rolcreaterole, r.rolcreatedb,
		       coalesce((
		           SELECT pg_catalog.array_agg(
		                      pg_catalog.format('%I.%I', n.nspname, c.relname)
		                      ORDER BY n.nspname, c.relname)
		           FROM pg_catalog.pg_class c
		           JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		           WHERE c.relowner = r.oid
		       ), '{}') AS owned,
		       coalesce((
		           SELECT pg_catalog.array_agg(m.rolname::pg_catalog.text ORDER BY m.rolname)
		           FROM pg_catalog.pg_roles m
		           WHERE m.oid <> r.oid
		             AND m.rolname <> $1
		             AND pg_catalog.pg_has_role(r.oid, m.oid, 'MEMBER')
		       ), '{}') AS member_of
		FROM pg_catalog.pg_roles r
		WHERE r.rolname = CURRENT_USER`, filterRole)
	if err != nil {
		return nil, err
	}
	if len(connected) != 1 {
		return nil, fmt.Errorf("found %d pg_roles rows for the connected role, want 1", len(connected))
	}
	problems := connectedRoleProblems(connected[0])

	weak, err := readWeakRoles(ctx, q, []string{filterRole, viewsRole})
	if err != nil {
		return nil, err
	}

	// pg_shdepend records the owner of every object, in this database or
	// shared, that belongs to a role other than the bootstrap superuser.
	// pg_identify_object always qualifies the name; pg_describe_object
	// leaves the schema off an object visible on the search_path.
	viewsOwns, err := collect(ctx, q, pgx.RowTo[string], `
		SELECT (SELECT o.type || ' ' || o.identity
		        FROM pg_catalog.pg_identify_object(d.classid, d.objid, d.objsubid) o)
		FROM pg_catalog.pg_shdepend d
		JOIN pg_catalog.pg_roles r ON r.oid = d.refobjid
		WHERE d.refclassid = 'pg_catalog.pg_authid'::pg_catalog.regclass
		  AND d.deptype = 'o'
		  AND r.rolname = $1
		  AND d.dbid IN (0, (SELECT oid FROM pg_catalog.pg_database
		                     WHERE datname = pg_catalog.current_database()))
		  AND NOT EXISTS (
		      SELECT 1
		      FROM pg_catalog.pg_class c
		      JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		      WHERE d.dbid <> 0
		        AND d.classid = 'pg_catalog.pg_class'::pg_catalog.regclass
		        AND c.oid = d.objid
		        AND c.relkind = 'v'
		        AND n.nspname IN ('gray', 'api'))
		ORDER BY 1`, viewsRole)
	if err != nil {
		return nil, err
	}

	for _, r := range weak {
		problems = append(problems, weakRoleProblems(r, viewsOwns)...)
	}
	return problems, nil
}

// readWeakRoles reads the pg_roles rows of the roles named, in name order,
// with a row whose Exists is false for each one that is missing.
func readWeakRoles(ctx context.Context, q Querier, names []string) ([]weakRole, error) {
	return collect(ctx, q, pgx.RowToStructByName[weakRole], `
		SELECT w.name, r.oid IS NOT NULL AS role_exists,
		       coalesce(r.rolsuper, false) AS rolsuper,
		       coalesce(r.rolbypassrls, false) AS rolbypassrls,
		       coalesce(r.rolreplication, false) AS rolreplication,
		       coalesce(r.rolcreaterole, false) AS rolcreaterole,
		       coalesce(r.rolcreatedb, false) AS rolcreatedb,
		       coalesce(r.rolcanlogin, false) AS rolcanlogin,
		       coalesce((
		           SELECT pg_catalog.array_agg(m.rolname::pg_catalog.text ORDER BY m.rolname)
		           FROM pg_catalog.pg_roles m
		           WHERE m.oid <> r.oid
		             AND pg_catalog.pg_has_role(r.oid, m.oid, 'MEMBER')
		       ), '{}') AS member_of
		FROM pg_catalog.unnest($1::pg_catalog.text[]) AS w (name)
		LEFT JOIN pg_catalog.pg_roles r ON r.rolname = w.name
		ORDER BY w.name`, names)
}

// connectedRoleProblems returns one problem listing every fault of the
// connected role me, or none.
func connectedRoleProblems(me connectedRole) []string {
	issues := me.faults()
	if len(me.Owned) > 0 {
		issues = append(issues, "owns relations: "+sample(me.Owned, 3))
	}
	if len(me.MemberOf) > 0 {
		issues = append(issues, fmt.Sprintf("is a member of %s (it may be a member of %s only)",
			strings.Join(me.MemberOf, ", "), filterRole))
	}
	if len(issues) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("role: %s (the connected role) %s", me.Name, strings.Join(issues, "; "))}
}

// weakRoleProblems returns one problem listing every fault of r, which is
// gray_views or gray_filter, or none. viewsOwns lists what gray_views owns
// beyond views in gray and api.
func weakRoleProblems(r weakRole, viewsOwns []string) []string {
	if !r.Exists {
		return []string{fmt.Sprintf("role: %s does not exist", r.Name)}
	}
	issues := r.faults()
	if r.CanLogin {
		issues = append(issues, "can log in")
	}
	if len(r.MemberOf) > 0 {
		issues = append(issues, fmt.Sprintf("is a member of %s (it may be a member of no role)",
			strings.Join(r.MemberOf, ", ")))
	}
	if r.Name == viewsRole && len(viewsOwns) > 0 {
		issues = append(issues, "owns more than views in gray and api: "+strings.Join(viewsOwns, ", "))
	}
	if len(issues) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("role: %s %s", r.Name, strings.Join(issues, "; "))}
}

// checkRLS reports, in one problem per table:
//   - every table in gray whose row-level security is not enabled, not
//     forced, or has no policy;
//   - every table in api, which holds only views, with the same faults;
//   - every foreign table in gray or api, since row-level security cannot be
//     enabled on one.
func checkRLS(ctx context.Context, q Querier) ([]string, error) {
	type table struct {
		Name                    string
		InAPI, Foreign          bool
		Enabled, Forced, Policy bool
	}
	tables, err := collect(ctx, q, pgx.RowToStructByPos[table], `
		SELECT pg_catalog.format('%I.%I', n.nspname, c.relname),
		       n.nspname = 'api', c.relkind = 'f',
		       c.relrowsecurity, c.relforcerowsecurity,
		       EXISTS (SELECT 1 FROM pg_catalog.pg_policy p WHERE p.polrelid = c.oid)
		FROM pg_catalog.pg_class c
		JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname IN ('gray', 'api')
		  AND c.relkind IN ('r', 'p', 'f')
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	var problems []string
	for _, t := range tables {
		if t.Foreign {
			problems = append(problems, fmt.Sprintf(
				"rls: foreign table %s: row-level security cannot be enabled on a foreign table", t.Name))
			continue
		}
		var issues []string
		if t.InAPI {
			issues = append(issues, "schema api holds only views")
		}
		if !t.Enabled {
			issues = append(issues, "row-level security is not enabled")
		}
		if !t.Forced {
			issues = append(issues, "row-level security is not forced")
		}
		if !t.Policy {
			issues = append(issues, "it has no policy")
		}
		if len(issues) > 0 {
			problems = append(problems, fmt.Sprintf("rls: table %s: %s", t.Name, strings.Join(issues, "; ")))
		}
	}
	return problems, nil
}

// userSchemas is the condition, on a pg_namespace aliased n, that limits the
// view and definer rules to every schema but the system's own. It uses
// starts_with, not LIKE 'pg\_temp%': with standard_conforming_strings off,
// that literal loses its backslash and its underscore matches any character,
// which would skip a schema named pgxtemp1.
const userSchemas = `n.nspname NOT IN ('pg_catalog', 'information_schema')
		  AND NOT pg_catalog.starts_with(n.nspname, 'pg_toast')
		  AND NOT pg_catalog.starts_with(n.nspname, 'pg_temp')`

// notSkippedExtensionMember is the condition, on an object with oid oid in
// catalog catalog and in the schema of a pg_namespace aliased n, that the
// object is in gray or api or does not belong to an extension. Extensions'
// objects elsewhere are the platform's, not this schema's. In gray and api
// nothing is skipped, so an object there cannot be hidden from the check by
// adding it to an extension.
func notSkippedExtensionMember(catalog, oid string) string {
	return fmt.Sprintf(`(n.nspname IN ('gray', 'api') OR NOT EXISTS (
		      SELECT 1 FROM pg_catalog.pg_depend e
		      WHERE e.classid = '%s'::pg_catalog.regclass
		        AND e.objid = %s
		        AND e.deptype = 'e'))`, catalog, oid)
}

// checkViews reports, outside the system schemas and skipping extensions'
// objects except in gray and api:
//   - every view that is neither security_invoker nor owned by gray_views
//     (spec 5.4). Any other view reads its tables with its owner's rights,
//     which may bypass row-level security;
//   - every materialized view. It holds the rows it was refreshed with and
//     is read without row-level security.
func checkViews(ctx context.Context, q Querier) ([]string, error) {
	type view struct {
		Name, Owner           string
		Materialized, Invoker bool
	}
	// Postgres stores a view's options as written ("on", "yes", "1", ...),
	// so security_invoker is read by casting it to boolean.
	views, err := collect(ctx, q, pgx.RowToStructByPos[view], `
		SELECT pg_catalog.format('%I.%I', n.nspname, c.relname),
		       pg_catalog.pg_get_userbyid(c.relowner),
		       c.relkind = 'm',
		       coalesce((
		           SELECT o.option_value::pg_catalog.bool
		           FROM pg_catalog.pg_options_to_table(c.reloptions) o
		           WHERE o.option_name = 'security_invoker'
		       ), false)
		FROM pg_catalog.pg_class c
		JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('v', 'm')
		  AND `+userSchemas+`
		  AND `+notSkippedExtensionMember("pg_catalog.pg_class", "c.oid")+`
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	var problems []string
	for _, v := range views {
		switch {
		case v.Materialized:
			problems = append(problems, fmt.Sprintf(
				"view: materialized view %s is read without row-level security; none may exist", v.Name))
		case !v.Invoker && v.Owner != viewsRole:
			problems = append(problems, fmt.Sprintf(
				"view: %s is neither security_invoker nor owned by %s (its owner is %s)",
				v.Name, viewsRole, v.Owner))
		}
	}
	return problems, nil
}

// checkDefiners reports, in one problem per function, every SECURITY
// DEFINER function outside the system schemas that is not on the allowlist
// or whose search_path is not pinned to exactly gray, pg_temp (spec 5.3). It
// skips extensions' functions except in gray and api.
func checkDefiners(ctx context.Context, q Querier) ([]string, error) {
	type definer struct {
		Name   string
		Config []string
	}
	definers, err := collect(ctx, q, pgx.RowToStructByPos[definer], `
		SELECT pg_catalog.format('%I.%I(%s)', n.nspname, p.proname,
		                         pg_catalog.oidvectortypes(p.proargtypes)),
		       coalesce(p.proconfig, '{}')
		FROM pg_catalog.pg_proc p
		JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace
		WHERE p.prosecdef
		  AND `+userSchemas+`
		  AND `+notSkippedExtensionMember("pg_catalog.pg_proc", "p.oid")+`
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	var problems []string
	for _, d := range definers {
		var issues []string
		if !slices.Contains(allowedDefiners, d.Name) {
			issues = append(issues, "is not on the allowlist")
		}
		if path, ok := searchPath(d.Config); !ok {
			issues = append(issues, "sets no search_path")
		} else if !slices.Equal(path, pinnedSearchPath) {
			issues = append(issues, fmt.Sprintf("has search_path %q, want %q",
				strings.Join(path, ", "), strings.Join(pinnedSearchPath, ", ")))
		}
		if len(issues) > 0 {
			problems = append(problems, fmt.Sprintf("definer: SECURITY DEFINER function %s %s",
				d.Name, strings.Join(issues, "; ")))
		}
	}
	return problems, nil
}

// searchPath returns the schemas a function's search_path setting lists,
// trimmed of the spaces Postgres puts after each comma, and whether it sets
// one at all. A quoted element keeps its quotes, so it matches no plain
// schema name.
func searchPath(config []string) ([]string, bool) {
	for _, setting := range config {
		value, ok := strings.CutPrefix(setting, "search_path=")
		if !ok {
			continue
		}
		schemas := strings.Split(value, ",")
		for i, s := range schemas {
			schemas[i] = strings.TrimSpace(s)
		}
		return schemas, true
	}
	return nil, false
}

// checkExecute reports every function in gray that PUBLIC may execute.
// Migrations grant EXECUTE per role (spec 5.3).
func checkExecute(ctx context.Context, q Querier) ([]string, error) {
	functions, err := collect(ctx, q, pgx.RowTo[string], `
		SELECT pg_catalog.format('%I.%I(%s)', n.nspname, p.proname,
		                         pg_catalog.oidvectortypes(p.proargtypes))
		FROM pg_catalog.pg_proc p
		JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace
		WHERE n.nspname = 'gray'
		  AND pg_catalog.has_function_privilege('public', p.oid, 'EXECUTE')
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	problems := make([]string, len(functions))
	for i, f := range functions {
		problems[i] = fmt.Sprintf("execute: PUBLIC holds EXECUTE on function %s", f)
	}
	return problems, nil
}

// checkMigration reports a migration state that is dirty or at another
// version than wantVersion, the newest migration in this build.
func checkMigration(ctx context.Context, q Querier, wantVersion uint) ([]string, error) {
	type state struct {
		Version int64
		Dirty   bool
	}
	states, err := collect(ctx, q, pgx.RowToStructByPos[state],
		`SELECT version, dirty FROM public.schema_migrations`)
	if err != nil {
		return nil, err
	}
	if len(states) != 1 {
		return []string{fmt.Sprintf(
			"migration: public.schema_migrations has %d rows, want one at version %d",
			len(states), wantVersion)}, nil
	}
	s := states[0]
	if !s.Dirty && s.Version >= 0 && uint64(s.Version) == uint64(wantVersion) {
		return nil, nil
	}
	return []string{fmt.Sprintf(
		"migration: the database is at version %d (dirty: %t), want version %d (dirty: false)",
		s.Version, s.Dirty, wantVersion)}, nil
}

// collect runs sql, scans every row with scan, and closes the rows.
func collect[T any](ctx context.Context, q Querier, scan pgx.RowToFunc[T], sql string, args ...any) ([]T, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scan)
}

// sample joins the first n names and says how many it leaves out.
func sample(names []string, n int) string {
	if len(names) <= n {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:n], ", "), len(names)-n)
}
