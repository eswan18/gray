package ops

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/text/unicode/norm"

	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/wire"
)

// Naming projects, labels and saved filters (MCP design 7.1). A project, a
// label or a saved filter may be named by its full id or by its name,
// ignoring case: the command-line client's rule (CLI design 6.1,
// internal/cli/resolve.go), so that a name means the same thing to an
// assistant as to gray. Tasks are never named so; they have references.
// TestNameMatchingIsTheServers, in internal/cli, holds the two matchers to
// one table of cases.

// Named is a project, a label or a saved filter as the naming rule sees it.
type Named struct {
	ID   uuid.UUID
	Name string
}

// MatchName finds what nameOrID names among things: the one whose full id
// it is (fullID), else the one whose name it is, compared as nameKey makes
// both. It returns the index of the match, or -1 and the index of every
// thing whose name matched when that is none or more than one. An id that
// is no thing's id is then compared as a name, as the CLI does. Two names
// that differ only in case are two of the same name, even when one is
// spelled exactly as given.
func MatchName(things []Named, nameOrID string) (match int, candidates []int) {
	if id, ok := fullID(nameOrID); ok {
		for i, t := range things {
			if t.ID == id {
				return i, nil
			}
		}
	}
	key := nameKey(nameOrID)
	for i, t := range things {
		if nameKey(t.Name) == key {
			candidates = append(candidates, i)
		}
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	return -1, candidates
}

// fullID reads s as a full id: 36 characters with hyphens, or 32 hex
// digits, in either case, with the white space around it trimmed. A prefix
// is never one. It is the CLI's fullID.
func fullID(s string) (uuid.UUID, bool) {
	s = strings.TrimSpace(s)
	if len(s) != 36 && len(s) != 32 {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(s)
	return id, err == nil
}

// nameKey is a name as the naming rule compares it: in Unicode's composed
// form (NFC); each tab, line feed, carriage return, line or paragraph
// separator and space of Unicode's Zs one space, each run of them one,
// none at either end; composed again; and each character case-folded to the
// least character of its simple-folding orbit, as strings.EqualFold
// compares. It is the CLI's foldKey but for one step: the CLI first cleans
// a name for a terminal (termtext.Clean), which makes every other control,
// bidirectional or invisible character, and an eleventh combining mark on
// one character, U+FFFD. That is not done here: an
// assistant is shown names JSON-escaped and gives them back exactly, so a
// name holding an ESC is matched by that ESC, not by a U+FFFD or by another
// control character the CLI would also have replaced.
func nameKey(s string) string {
	s = norm.NFC.String(s)
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
		if nameSpace(r) {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	composed := norm.NFC.String(b.String())
	b.Reset()
	for _, r := range composed {
		b.WriteRune(leastFold(r))
	}
	return b.String()
}

// nameSpace reports whether r is white space that nameKey makes one space:
// the CLI's cleaner makes a tab, a line feed, a carriage return and a line
// or paragraph separator one, and its squeezing a tab and any of Unicode's
// Zs.
func nameSpace(r rune) bool {
	return r == '\t' || r == '\n' || r == '\r' || r == '\U00002028' || r == '\U00002029' || unicode.Is(unicode.Zs, r)
}

// leastFold is the least character of r's simple case-folding orbit.
func leastFold(r rune) rune {
	least := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		least = min(least, f)
	}
	return least
}

// maxQuotedName is the most of a name, in characters, that an error quotes:
// a name is at most maxName.
const maxQuotedName = maxName

// quoteName is a name given by a request as an error quotes it: without the
// white space around it, a Go string literal, so that every control
// character in it is escaped and it stays one line, cut to maxQuotedName
// characters and then ended with "…".
func quoteName(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > maxQuotedName {
		return strconv.Quote(string(r[:maxQuotedName])) + "…"
	}
	return strconv.Quote(s)
}

// nameKind is how the naming rule's errors speak of one kind of thing.
type nameKind struct {
	field string // the request's member that named it
	one   string // what one is called in "no ... is named"
	kind  string // what one is called in "more than one ..."
	many  string // what several are called
	// quoted: the line before several candidates quotes the name given, as
	// one member holds every name's problems.
	quoted bool
}

var (
	projectNames = nameKind{field: "project", one: "project", kind: "project", many: "projects"}
	labelNames   = nameKind{field: "labels", one: "label of the project", kind: "label", many: "labels", quoted: true}
	filterNames  = nameKind{field: "filter", one: "saved filter", kind: "saved filter", many: "saved filters"}
)

// problem is what is wrong with nameOrID, which matched none or several of
// things, candidates the indexes of those it matched, as lines, each one
// line of text: for none, one line saying no such name or id; for several,
// how many matched, then each candidate, in list order, as its id, a space
// and its name quoted as the name given is (quoteName), since a person
// wrote it, the first maxCandidates of them, then, when not every match is
// listed, how many more, as an ambiguous task reference is answered
// (ambiguous). Each candidate is an element of its own, and its name one
// quoted line with every control character and quote escaped, so that no
// name can pass for another candidate or for the server's own words.
func (k nameKind) problem(things []Named, nameOrID string, candidates []int) []string {
	if len(candidates) == 0 {
		if id, ok := fullID(nameOrID); ok {
			return []string{"no " + k.one + " has the id " + id.String()}
		}
		return []string{"no " + k.one + " is named " + quoteName(nameOrID)}
	}
	head := "that name"
	if k.quoted {
		head = "the name " + quoteName(nameOrID)
	}
	listed := candidates[:min(len(candidates), maxCandidates)]
	lines := make([]string, 0, len(listed)+2)
	lines = append(lines, fmt.Sprintf("%s matches %d %s; give the id:", head, len(candidates), k.many))
	for _, i := range listed {
		lines = append(lines, things[i].ID.String()+" "+quoteName(things[i].Name))
	}
	if more := len(candidates) - len(listed); more > 0 {
		lines = append(lines, fmt.Sprintf("and %d more", more))
	}
	return lines
}

// notFound is the VALIDATION_ERROR, on k's member, for nameOrID, which
// matched none or several of things (problem). Its message names nothing
// the request gave.
func (k nameKind) notFound(things []Named, nameOrID string, candidates []int) *Error {
	msg := invalid
	if len(candidates) > 0 {
		msg = "That name matches more than one " + k.kind
	}
	return Validation(msg, map[string][]string{k.field: k.problem(things, nameOrID, candidates)})
}

// namePageSize is how many of a list the resolvers read at once: the most a
// list gives. It is a variable only so that a test can lower it
// (SetNamePageSize), to read many pages of a few rows.
var namePageSize = MaxLimit

// everyPage reads every page of a list with get, size at a time, oldest
// first, until a page is not full, and returns the rows, each once. Each
// page is its own statement, which at READ COMMITTED sees what committed
// before it: a row made meanwhile comes last, after the pages already read,
// and one that a row deleted meanwhile pushes back onto a page already read
// would come twice, so a row seen before is not taken again.
func everyPage[T any](size int, get func(store.Page) ([]T, error), id func(T) uuid.UUID) ([]T, error) {
	var all []T
	seen := map[uuid.UUID]bool{}
	for offset := 0; ; offset += size {
		page, err := get(store.Page{Limit: size, Offset: offset, Sort: "created_at"})
		if err != nil {
			return nil, err
		}
		for _, row := range page {
			if !seen[id(row)] {
				seen[id(row)] = true
				all = append(all, row)
			}
		}
		if len(page) < size {
			return all, nil
		}
	}
}

// ResolveProject finds the live project, of those the caller is a member
// of, that nameOrID names (MatchName): by its full id or by its name,
// ignoring case. It reads every page of the caller's projects in one
// transaction. None is a VALIDATION_ERROR on project, `no project is named
// "X"` or "no project has the id <id>"; several is one on project, "That
// name matches more than one project", listing them (nameKind.problem).
func (o *Ops) ResolveProject(ctx context.Context, userID uuid.UUID, nameOrID string) (wire.Project, error) {
	var p wire.Project
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		list, err := everyPage(namePageSize, func(page store.Page) ([]wire.Project, error) {
			return store.ListProjects(ctx, tx, page)
		}, func(p wire.Project) uuid.UUID { return p.ID })
		if err != nil {
			return err
		}
		things := make([]Named, len(list))
		for i, p := range list {
			things[i] = Named{p.ID, p.Name}
		}
		i, candidates := MatchName(things, nameOrID)
		if i < 0 {
			return projectNames.notFound(things, nameOrID, candidates)
		}
		p = list[i]
		return nil
	})
	if err != nil {
		return wire.Project{}, o.fail(ctx, "resolve project", err)
	}
	return p, nil
}

// ResolveLabels finds, among the live labels of the live project
// projectID, the label each of namesOrIDs names (MatchName), in the order
// given, each label once however often it is named. projectID must be a
// project the caller is a member of, else NOT_FOUND, as listing its labels
// answers. More than MaxLabelsPerTask names are refused first, before
// anything is looked up, as a task may have no more. Every name that names
// none of the project's labels, or several, is reported together, on
// labels, in the order given: `no label of the project is named "X"`, "no
// label of the project has the id <id>" (a label of another project
// included), or `the name "X" matches N labels; give the id:` and the
// candidates (nameKind.problem). It reads every page of the project's
// labels in one transaction.
func (o *Ops) ResolveLabels(ctx context.Context, userID, projectID uuid.UUID, namesOrIDs []string) ([]wire.Label, error) {
	if len(namesOrIDs) > MaxLabelsPerTask {
		return nil, Validation(invalid, map[string][]string{labelNames.field: {tooManyLabelsMsg()}})
	}
	out := []wire.Label{}
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		list, err := everyPage(namePageSize, func(page store.Page) ([]wire.Label, error) {
			return store.ListLabels(ctx, tx, projectID, page)
		}, func(l wire.Label) uuid.UUID { return l.ID })
		if err != nil {
			return err
		}
		things := make([]Named, len(list))
		for i, l := range list {
			things[i] = Named{l.ID, l.Name}
		}
		var problems []string
		taken, reported := map[uuid.UUID]bool{}, map[string]bool{}
		for _, n := range namesOrIDs {
			i, candidates := MatchName(things, n)
			switch {
			case i >= 0 && !taken[list[i].ID]:
				taken[list[i].ID] = true
				out = append(out, list[i])
			case i < 0 && !reported[n]:
				reported[n] = true
				problems = append(problems, labelNames.problem(things, n, candidates)...)
			}
		}
		if len(problems) > 0 {
			return Validation(invalid, map[string][]string{labelNames.field: problems})
		}
		return nil
	})
	if err != nil {
		return nil, o.fail(ctx, "resolve labels", err)
	}
	return out, nil
}

// ResolveFilter finds the caller's live saved filter that nameOrID names
// (MatchName): by its full id or by its name, ignoring case. It reads every
// page of the caller's saved filters in one transaction. None is a
// VALIDATION_ERROR on filter, `no saved filter is named "X"` or "no saved
// filter has the id <id>"; several is one on filter, "That name matches
// more than one saved filter", listing them (nameKind.problem).
func (o *Ops) ResolveFilter(ctx context.Context, userID uuid.UUID, nameOrID string) (wire.SavedFilter, error) {
	var f wire.SavedFilter
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		list, err := everyPage(namePageSize, func(page store.Page) ([]wire.SavedFilter, error) {
			return store.ListFilters(ctx, tx, page)
		}, func(f wire.SavedFilter) uuid.UUID { return f.ID })
		if err != nil {
			return err
		}
		things := make([]Named, len(list))
		for i, f := range list {
			things[i] = Named{f.ID, f.Name}
		}
		i, candidates := MatchName(things, nameOrID)
		if i < 0 {
			return filterNames.notFound(things, nameOrID, candidates)
		}
		f = list[i]
		return nil
	})
	if err != nil {
		return wire.SavedFilter{}, o.fail(ctx, "resolve filter", err)
	}
	return f, nil
}
