package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/internal/cli/termtext"
	"github.com/eswan18/gray/api/wire"
)

// Naming things (design 5 and 6.1). A task is named by a reference, which
// the server resolves; a project, a label or a saved filter by its exact
// name, ignoring case, or by its full id, which gray resolves from the
// server's lists. Nothing is ever matched by a prefix of its id but a
// task, and a name that could mean two things is an error that lists them.

// Reference lengths (design 5): a prefix of an id of 4 to 32 hex digits.
const (
	minRefDigits = 4
	maxRefDigits = 32
)

// parseRef reads a task reference as the server takes one (design 5): 4 to
// 32 hex digits, case and hyphens ignored, which a full id is too. It
// returns the reference lower case without hyphens. Anything else is a
// *UsageError, so that a mistyped reference sends nothing.
func parseRef(s string) (string, error) {
	ref := strings.ToLower(strings.ReplaceAll(s, "-", ""))
	if len(ref) < minRefDigits || len(ref) > maxRefDigits || !isHex(ref) {
		return "", &UsageError{Msg: fmt.Sprintf("%s is not a task reference: give its short id as gray shows it "+
			"(4 to 32 hex digits, such as a3f9), or its full id", quoteArg(s))}
	}
	return ref, nil
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// maxQuotedArg is how much of an argument an error quotes, in runes.
const maxQuotedArg = 40

// quoteArg is an argument as an error quotes it: a Go string literal, so
// that nothing in it is shown raw, of at most maxQuotedArg runes.
func quoteArg(s string) string {
	if r := []rune(s); len(r) > maxQuotedArg {
		return strconv.Quote(string(r[:maxQuotedArg])) + "…"
	}
	return strconv.Quote(s)
}

// fullID reads s as a full id: 36 characters with hyphens, or 32 hex
// digits, in either case. A prefix is never one.
func fullID(s string) (uuid.UUID, bool) {
	s = strings.TrimSpace(s)
	if len(s) != 36 && len(s) != 32 {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(s)
	return id, err == nil
}

// msgDeleted is the server's message for a reference whose one match is
// deleted (server design 7.2).
const msgDeleted = "That task was deleted"

// refKind is what was wrong with a reference the server could not resolve
// to one live task.
type refKind int

const (
	refNotFound refKind = iota + 1
	refDeleted
	refAmbiguous
)

// refError is a reference the server answered without one live task: none
// matches it, its one match is deleted, or it matches several, whose
// candidates the server lists (one to an element of fields.task, each made
// one line here). Shown alone, it is the server's answer as Run shows it;
// tasksByRefs lists several.
type refError struct {
	ref   string // as given
	kind  refKind
	lines []string // refAmbiguous: the server's lines, each one cleaned line
	api   *client.APIError
}

func (e *refError) Error() string {
	switch e.kind {
	case refNotFound:
		return "no task matches " + e.ref
	case refDeleted:
		return e.api.Message
	}
	return e.api.Error()
}

// Unwrap is the server's answer; for an ambiguous reference, rewritten so
// that Run shows the candidates under REF, one to a line.
func (e *refError) Unwrap() error { return e.api }

// item is e as one line of a list of references and the lines below it.
func (e *refError) item() []string {
	switch e.kind {
	case refNotFound:
		return []string{e.ref + ": no task matches"}
	case refDeleted:
		return []string{e.ref + ": " + e.api.Message}
	}
	out := []string{e.ref + ": " + e.lines[0]}
	for _, l := range e.lines[1:] {
		out = append(out, "  "+l)
	}
	return out
}

// asRefError makes the server's answer to GET /tasks/{ref} a *refError
// when it says the reference names no one live task, and returns any
// other error as it is. width is stderr's columns when it is a terminal,
// else 0 (candidateLines).
func asRefError(ref string, err error, width int) error {
	var api *client.APIError
	if !errors.As(err, &api) {
		return err
	}
	switch {
	case api.Status == http.StatusNotFound && api.Code == client.CodeNotFound && api.Message == msgDeleted:
		return &refError{ref: ref, kind: refDeleted, api: api}
	case api.Status == http.StatusNotFound && api.Code == client.CodeNotFound:
		return &refError{ref: ref, kind: refNotFound, api: api}
	case api.Status == http.StatusBadRequest && api.Code == client.CodeValidation && len(api.Fields["task"]) > 0:
		lines := candidateLines(api.Fields["task"], width)
		shown := *api
		shown.Fields = map[string][]string{"task": {strings.Join(lines, "\n")}}
		return &refError{ref: ref, kind: refAmbiguous, lines: lines, api: &shown}
	}
	return err
}

// candidateIndent is the most columns an error indents a candidate's line
// by: under "  REF: ".
const candidateIndent = 7

// candidateLines are the server's lines of an ambiguous reference (how many
// matched, then each candidate, then how many more), each cleaned to one
// line with its runs of spaces made one: whatever a title held, it cannot
// add a line of its own. On a terminal of width columns (above 0), each
// line after the first is cut to fit it with "…", never wrapped, so that
// no part of a title can reach the left of a line where it would pass for
// a candidate. A server before the list was data sent the lines in one
// element, joined by newlines around raw titles; that is shown as one
// line, since no line in it can be told from a forged one.
func candidateLines(msgs []string, width int) []string {
	lines := make([]string, 0, len(msgs))
	for i, m := range msgs {
		line := termtext.Squeeze(termtext.CleanCut(m, maxShown))
		if i > 0 && width > 0 {
			line = termtext.CutMax(line, max(width-candidateIndent, minCandidateWidth))
		}
		lines = append(lines, line)
	}
	return lines
}

// minCandidateWidth is the fewest columns a candidate is cut to: its short
// id and a little of its title.
const minCandidateWidth = 12

// taskByRef is GET /tasks/{ref}: the task ref names, or why it names none.
// ref is checked for shape first (parseRef), and a malformed one sends
// nothing. A reference that matches no task, a deleted task or several
// tasks is a *refError.
func (a *app) taskByRef(ctx context.Context, c *client.Client, ref string) (client.Result[wire.Task], error) {
	parsed, err := parseRef(ref)
	if err != nil {
		return client.Result[wire.Task]{}, err
	}
	r, err := c.GetTask(ctx, parsed)
	if err != nil {
		return client.Result[wire.Task]{}, asRefError(ref, err, a.env.ErrWidth)
	}
	return r, nil
}

// tasksByRefs resolves every reference before anything is done to any
// task: each is checked for shape first, so that one malformed reference
// sends nothing; then each is fetched, one at a time, in the order given.
// A task named twice is returned once. If any reference names no one live
// task, it returns an error listing each that does not, and no task;
// any other failure ends it at once.
func (a *app) tasksByRefs(ctx context.Context, c *client.Client, refs []string) ([]wire.Task, error) {
	for _, ref := range refs {
		if _, err := parseRef(ref); err != nil {
			return nil, err
		}
	}
	var tasks []wire.Task
	var failed []*refError
	seen := map[uuid.UUID]bool{}
	for _, ref := range refs {
		r, err := a.taskByRef(ctx, c, ref)
		var re *refError
		switch {
		case errors.As(err, &re):
			failed = append(failed, re)
			continue
		case err != nil:
			return nil, err
		}
		if !seen[r.Value.ID] {
			seen[r.Value.ID] = true
			tasks = append(tasks, r.Value)
		}
	}
	switch {
	case len(failed) == 0:
		return tasks, nil
	case len(refs) == 1:
		return nil, failed[0]
	}
	var items []string
	for _, f := range failed {
		items = append(items, f.item()...)
	}
	return nil, &render.ListError{
		Message: fmt.Sprintf("%d of the %d references did not name one task; nothing was done", len(failed), len(refs)),
		Items:   items,
	}
}

// named is a project, a label or a saved filter as name resolution sees it.
type named struct {
	id   uuid.UUID
	name string
}

// nameKey is a name as gray compares names: as gray shows it (cleaned,
// termtext.Clean), each run of spaces made one (termtext.Squeeze, as gray
// shows names and sends new ones), without the white space around it, in
// Unicode's composed form (NFC), so that an accent typed as a combining mark
// matches the accented letter. A name can be typed as it is shown, and a
// name gray sent is found by what was typed for it.
func nameKey(s string) string {
	return norm.NFC.String(strings.TrimSpace(termtext.Squeeze(termtext.Clean(norm.NFC.String(s)))))
}

// foldKey is a name as gray compares names ignoring case: nameKey, each
// character then case-folded (simple folding, to the smallest character of
// its case orbit, as strings.EqualFold compares), so that two names that
// strings.EqualFold finds equal have one key.
func foldKey(s string) string {
	var b strings.Builder
	for _, r := range nameKey(s) {
		least := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			least = min(least, f)
		}
		b.WriteRune(least)
	}
	return b.String()
}

// resolveName finds what nameOrID names among things: the one whose full
// id it is, else the one whose name it is ignoring case, compared as
// foldKey makes them. It returns the index of the match, or the indexes of
// every candidate when there is none or more than one. Two names that
// differ only in case are two of the same name (design 6.1), even when one
// is spelled exactly as given (Task 10 review, M4): exactAmong says which,
// for a lookup that only reads.
func resolveName(things []named, nameOrID string) (int, []int) {
	if id, ok := fullID(nameOrID); ok {
		for i, t := range things {
			if t.id == id {
				return i, nil
			}
		}
	}
	key := foldKey(nameOrID)
	var matches []int
	for i, t := range things {
		if foldKey(t.name) == key {
			matches = append(matches, i)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	return -1, matches
}

// exactAmong is the one of candidates, indexes into things, whose name is
// spelled exactly as nameOrID (as nameKey makes both), or -1.
func exactAmong(things []named, candidates []int, nameOrID string) int {
	exact := -1
	for _, i := range candidates {
		if nameKey(things[i].name) == nameKey(nameOrID) {
			if exact >= 0 {
				return -1
			}
			exact = i
		}
	}
	return exact
}

// ambiguous is a name that means several things, listed (render.ListError).
// exact is the one of them spelled exactly as given, or nil: a lookup that
// changes nothing may take it (projectToRead, filterToRead); one that
// changes anything may not.
type ambiguous[T any] struct {
	list  *render.ListError
	exact *T
}

func (e *ambiguous[T]) Error() string { return e.list.Error() }
func (e *ambiguous[T]) Unwrap() error { return e.list }

// resolveProject finds the project nameOrID names among ps: by its full
// id, or by its name ignoring case (design 6.1). None is an error that
// says where to look; several are an error listing each with its id, by
// which one can be named.
func resolveProject(ps []wire.Project, nameOrID string) (wire.Project, error) {
	things := make([]named, len(ps))
	for i, p := range ps {
		things[i] = named{p.ID, p.Name}
	}
	i, candidates := resolveName(things, nameOrID)
	switch {
	case i >= 0:
		return ps[i], nil
	case len(candidates) == 0:
		if id, ok := fullID(nameOrID); ok {
			return wire.Project{}, fmt.Errorf("no project has the id %s (see gray project list)", id)
		}
		return wire.Project{}, fmt.Errorf("no project named %s (see gray project list)", quoteArg(strings.TrimSpace(nameOrID)))
	}
	items := make([]string, len(candidates))
	for k, c := range candidates {
		items[k] = ps[c].ID.String() + "  " + ps[c].Name
	}
	amb := &ambiguous[wire.Project]{list: &render.ListError{
		Message: fmt.Sprintf("%d projects are named %s, in any case; give one by its id", len(candidates),
			quoteArg(strings.TrimSpace(nameOrID))),
		Items: items,
	}}
	if e := exactAmong(things, candidates, nameOrID); e >= 0 {
		amb.exact = &ps[e]
	}
	return wire.Project{}, amb
}

// resolveLabels finds each of names among ls, the labels of the task's
// project, in the order given: by full id, or by name ignoring case.
// project is how the project is named in a message: its name, or "" for
// the personal project. A name that is not there is an error saying how to
// create it, never a label created for it (design 6.1); several such are
// listed, one to a line.
func resolveLabels(ls []wire.Label, names []string, project string) ([]wire.Label, error) {
	things := make([]named, len(ls))
	for i, l := range ls {
		things[i] = named{l.ID, l.Name}
	}
	where, flag := "your personal project", ""
	if project != "" {
		where, flag = "project "+project, " --project "+shellWord(project)
	}
	var out []wire.Label
	var missing []string
	for _, n := range names {
		i, candidates := resolveName(things, n)
		switch {
		case i >= 0:
			out = append(out, ls[i])
			continue
		case len(candidates) > 1:
			items := make([]string, len(candidates))
			for k, c := range candidates {
				items[k] = ls[c].ID.String() + "  " + ls[c].Name
			}
			return nil, &render.ListError{
				Message: fmt.Sprintf("%d labels in %s are named %s, in any case; give one by its id",
					len(candidates), where, quoteArg(strings.TrimSpace(n))),
				Items: items,
			}
		}
		missing = append(missing, strings.TrimSpace(n))
	}
	// A missing full id is no name to create: it is another project's
	// label, or no label at all (review M5).
	noSuchID := func(m string) (string, bool) {
		if id, ok := fullID(m); ok {
			return "no label of " + where + " has the id " + id.String(), true
		}
		return "", false
	}
	list := " (see gray label list" + flag + ")"
	switch len(missing) {
	case 0:
		return out, nil
	case 1:
		if msg, ok := noSuchID(missing[0]); ok {
			return nil, errors.New(msg + list)
		}
		return nil, fmt.Errorf("no label %s in %s; create it with: gray label add %s%s",
			quoteArg(missing[0]), where, shellWord(missing[0]), flag)
	}
	items := make([]string, len(missing))
	for k, m := range missing {
		if msg, ok := noSuchID(m); ok {
			items[k] = msg
			continue
		}
		items[k] = "gray label add " + shellWord(m) + flag
	}
	return nil, &render.ListError{
		Message: fmt.Sprintf("%d labels are not in %s; create them first", len(missing), where),
		Items:   items,
	}
}

// resolveFilter finds the saved filter name names among fs: by its full
// id, or by its name ignoring case.
func resolveFilter(fs []wire.SavedFilter, name string) (wire.SavedFilter, error) {
	things := make([]named, len(fs))
	for i, f := range fs {
		things[i] = named{f.ID, f.Name}
	}
	i, candidates := resolveName(things, name)
	switch {
	case i >= 0:
		return fs[i], nil
	case len(candidates) == 0:
		if id, ok := fullID(name); ok {
			return wire.SavedFilter{}, fmt.Errorf("no saved filter has the id %s (see gray filter list)", id)
		}
		return wire.SavedFilter{}, fmt.Errorf("no saved filter named %s (see gray filter list)", quoteArg(strings.TrimSpace(name)))
	}
	items := make([]string, len(candidates))
	for k, c := range candidates {
		items[k] = fs[c].ID.String() + "  " + fs[c].Name
	}
	amb := &ambiguous[wire.SavedFilter]{list: &render.ListError{
		Message: fmt.Sprintf("%d saved filters are named %s, in any case; give one by its id",
			len(candidates), quoteArg(strings.TrimSpace(name))),
		Items: items,
	}}
	if e := exactAmong(things, candidates, name); e >= 0 {
		amb.exact = &fs[e]
	}
	return wire.SavedFilter{}, amb
}

// pageSize is how many a lookup asks for at once: the most a list gives.
const pageSize = 1000

// allPages gets every page of a list, pageSize at a time, until a page is
// not full: one request for anyone with fewer than pageSize of them.
func allPages[T any](ctx context.Context, get func(context.Context, wire.ListParams) (client.Result[[]T], error)) ([]T, error) {
	all, _, err := allPagesRaw(ctx, get)
	return all, err
}

// allPagesRaw is allPages that also returns each page's body as the server
// sent it, for --json (jsonPages).
func allPagesRaw[T any](ctx context.Context, get func(context.Context, wire.ListParams) (client.Result[[]T], error)) ([]T, [][]byte, error) {
	var all []T
	var raws [][]byte
	for offset := 0; ; offset += pageSize {
		r, err := get(ctx, wire.ListParams{Limit: pageSize, Offset: offset})
		if err != nil {
			return nil, nil, err
		}
		all = append(all, r.Value...)
		raws = append(raws, r.Raw)
		if len(r.Value) < pageSize {
			return all, raws, nil
		}
	}
}

// project finds the project nameOrID names: a full id as it is, with no
// request; a name from the caller's projects (GET /projects).
func (a *app) project(ctx context.Context, c *client.Client, nameOrID string) (wire.Project, error) {
	if id, ok := fullID(nameOrID); ok {
		return wire.Project{ID: id, Name: id.String()}, nil
	}
	ps, err := allPages(ctx, c.ListProjects)
	if err != nil {
		return wire.Project{}, err
	}
	return resolveProject(ps, nameOrID)
}

// projectToRead is project, for a command that only reads: of names that
// differ only in case, the one spelled exactly as given is taken, and a
// note on stderr says that another differs from it only in case.
func (a *app) projectToRead(ctx context.Context, c *client.Client, nameOrID string) (wire.Project, error) {
	p, err := a.project(ctx, c, nameOrID)
	var amb *ambiguous[wire.Project]
	if errors.As(err, &amb) && amb.exact != nil {
		a.noteCaseTwin("project", amb.exact.Name)
		return *amb.exact, nil
	}
	return p, err
}

// noteCaseTwin is the note of a read-only lookup that took the what named
// exactly name, though another's name differs from it only in case.
func (a *app) noteCaseTwin(what, name string) {
	a.notice("note: took the " + what + " named exactly " + quotedName(name) +
		"; another's name differs from it only in case (give an id to name that one)")
}

// labelsOf is every label of project id (GET /projects/{id}/labels). A
// project the server does not find is named in the error by shown.
func (a *app) labelsOf(ctx context.Context, c *client.Client, id uuid.UUID, shown string) ([]wire.Label, error) {
	ls, err := allPages(ctx, func(ctx context.Context, lp wire.ListParams) (client.Result[[]wire.Label], error) {
		return c.ListLabels(ctx, id, lp)
	})
	if err != nil {
		return nil, projectNotFound(err, shown)
	}
	return ls, nil
}

// projectNotFound says which project a NOT_FOUND was about: one given by
// an id that is not the caller's, or one deleted since it was looked up.
func projectNotFound(err error, shown string) error {
	var api *client.APIError
	if shown != "" && errors.As(err, &api) && api.Status == http.StatusNotFound {
		return &notFoundError{msg: fmt.Sprintf("no project %s was found (see gray project list)", quoteArg(shown)), err: err}
	}
	return err
}

// notFoundError is the server's NOT_FOUND, said of what was not found.
type notFoundError struct {
	msg string
	err error
}

func (e *notFoundError) Error() string { return e.msg }
func (e *notFoundError) Unwrap() error { return e.err }

// filter finds the saved filter name names: a full id as it is, with no
// request (known is then false: its expression is not known); a name from
// the caller's filters (GET /filters).
func (a *app) filter(ctx context.Context, c *client.Client, name string) (f wire.SavedFilter, known bool, err error) {
	if id, ok := fullID(name); ok {
		return wire.SavedFilter{ID: id}, false, nil
	}
	fs, err := allPages(ctx, c.ListFilters)
	if err != nil {
		return wire.SavedFilter{}, false, err
	}
	f, err = resolveFilter(fs, name)
	return f, err == nil, err
}

// filterToRead is filter, for a command that only reads: of names that
// differ only in case, the one spelled exactly as given is taken, with a
// note on stderr, as projectToRead does.
func (a *app) filterToRead(ctx context.Context, c *client.Client, name string) (wire.SavedFilter, bool, error) {
	f, known, err := a.filter(ctx, c, name)
	var amb *ambiguous[wire.SavedFilter]
	if errors.As(err, &amb) && amb.exact != nil {
		a.noteCaseTwin("saved filter", amb.exact.Name)
		return *amb.exact, true, nil
	}
	return f, known, err
}

// safeWord is a word a shell takes as it is.
var safeWord = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]+$`)

// shellWord is s as one word of a command a person can paste into a POSIX
// shell: as it is when that is safe, else in single quotes.
func shellWord(s string) string {
	if safeWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// maxNameChars is the most characters a project's, a label's or a saved
// filter's name may have, without the white space around it, as the
// server counts them.
const maxNameChars = 100

// newName is the name gray sends for a project, a label or a saved filter
// (what) being added or renamed: its words joined by single spaces, each
// run of spaces made one (termtext.Squeeze) and the white space around it
// trimmed, so that the name stored is the one gray shows and matches
// (nameKey). One the server would refuse is refused first, with nothing
// sent: none, more than 100 characters, or not valid UTF-8.
func newName(what string, words []string) (string, error) {
	joined := strings.Join(words, " ")
	if !utf8.ValidString(joined) {
		return "", &UsageError{Msg: fmt.Sprintf("the %s's name is not valid UTF-8", what)}
	}
	name := strings.TrimSpace(termtext.Squeeze(joined))
	switch n := utf8.RuneCountInString(name); {
	case n == 0:
		return "", &UsageError{Msg: fmt.Sprintf("the %s's name is empty: give it a name", what)}
	case n > maxNameChars:
		return "", &UsageError{Msg: fmt.Sprintf("the %s's name has %d characters; a name may have at most %d", what, n, maxNameChars)}
	}
	if kind, r := unshown(name); kind != "" {
		return "", &UsageError{Msg: fmt.Sprintf("the %s's name holds %s (U+%04X), which gray would not show as it is: "+
			"give a name without it", what, kind, r)}
	}
	if !termtext.Visible(name) {
		return "", &UsageError{Msg: fmt.Sprintf("the %s's name shows nothing: give it a name with a letter, digit or symbol", what)}
	}
	return name, nil
}

// unshown finds, in name, the first character that cleaning
// (termtext.Clean) would not keep as it is, and says what kind it is: a
// control character, a bidirectional control, a line or paragraph
// separator, or an invisible character. "" when cleaning keeps name
// whole. A name gray shows otherwise than it is would be one gray could
// not be asked for by name, and could pass for another (Task 10 review,
// M6).
func unshown(name string) (kind string, r rune) {
	if termtext.Clean(name) == name {
		return "", 0
	}
	clean := []rune(termtext.Clean(name))
	for i, c := range []rune(name) {
		if i < len(clean) && clean[i] == c {
			continue
		}
		switch {
		case c < 0x20 || c == 0x7f || c >= 0x80 && c <= 0x9f:
			return "a control character", c
		case c == 0x2028 || c == 0x2029:
			return "a line or paragraph separator", c
		case c == 0x061c || c == 0x200e || c == 0x200f || c >= 0x202a && c <= 0x202e || c >= 0x2066 && c <= 0x2069:
			return "a bidirectional control", c
		case c == utf8.RuneError:
			return "an invalid character", c
		}
		return "an invisible character", c
	}
	return "a character gray would not show as it is", 0
}

// activeHelpMarker begins a line of completion that cobra shows as help
// rather than offers.
const activeHelpMarker = "_activeHelp_"

// plainName reports whether name, a project's, a label's or a saved
// filter's, can be typed as gray shows it and still name it: nothing in it
// is cleaned or made one space, it shows something, it has no white space
// around it, a command line does not read it as a flag, and it is no
// longer than a name may be.
func plainName(name string) bool {
	return name != "" && termtext.Clean(name) == name && termtext.Squeeze(name) == name &&
		strings.TrimSpace(name) == name && termtext.Visible(name) && !strings.HasPrefix(name, "-") &&
		!strings.HasPrefix(name, activeHelpMarker) && utf8.RuneCountInString(name) <= maxNameChars
}

// nameOrID is how a command gray prints, such as an undo, names a project,
// a label or a saved filter: by its name, as one shell word, when that is
// plain (plainName) and no wider than an action line shows a name, else by
// its full id.
func nameOrID(name string, id uuid.UUID) string {
	if plainName(name) && termtext.Width(name) <= maxProjectShown {
		return shellWord(name)
	}
	return id.String()
}

// uniqueNameOrID is how a hint names a thing just made, id: by its name
// (nameOrID) when no other of others, read after it was made, has that
// name in any case, else by its id; by its id too when others could not
// be read (ok false), since a name shared would make the hint ambiguous
// (Task 10 review, M5).
func uniqueNameOrID(name string, id uuid.UUID, others []named, ok bool) string {
	if !ok {
		return id.String()
	}
	for _, o := range others {
		if o.id != id && foldKey(o.name) == foldKey(name) {
			return id.String()
		}
	}
	return nameOrID(name, id)
}

// maxNameAsked bounds a name or a title in a question, in columns.
const maxNameAsked = 60

// quotedName is name as a question quotes it: cleaned to one line, runs of
// spaces made one, cut to 60 columns, a quote or a backslash in it escaped
// so that no name can seem to end its quotes and go on as the question.
func quotedName(name string) string {
	s := termtext.Squeeze(termtext.CleanCut(name, maxNameAsked))
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// argWord is s as the last argument of a command a person can paste into a
// POSIX shell: one shell word (shellWord), after -- when it would otherwise
// be read as a flag.
func argWord(s string) string {
	if strings.HasPrefix(s, "-") {
		return "-- " + shellWord(s)
	}
	return shellWord(s)
}
