package cli

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/internal/cli/termtext"
	"github.com/eswan18/gray/api/wire"
)

// Shell completion (design 6). cobra's completion command writes the
// scripts for bash, zsh, fish and PowerShell; at each Tab the shell runs
// gray __complete with the words typed, and the functions here offer what
// can come next: task references and the names of projects, labels and
// saved filters, from the server, and the settings' keys and values.
//
// A shell waits on them, so they never make it wait long and never ask
// anything (the plan's calls):
//
//   - The server is the one the command line names: cobra runs gray's
//     setup for __complete with none of the line's flags read, so each
//     function resolves the preferences again from the final command's
//     flags (--server among them).
//   - They use the stored access token only while it is fresh (freshTokens):
//     no refresh, no lock, no sign-in, no browser.
//   - Everything they do is bounded by Env.CompletionWait, 2 s: the
//     requests, and each call to the keychain.
//   - No request is sent again: not after BUSY or TIMEOUT, and not after a
//     401 with a renewed token.
//   - Every error is an empty list, and nothing is written on stderr but
//     cobra's own line, which the scripts throw away.
//   - What they offer is safe for cobra's protocol, a candidate and its
//     description to a line, split at a tab: a task's short id or full id;
//     a name only when typing it back names that one thing (plainName),
//     else the full id; descriptions cleaned to one line. At most
//     maxCandidates are offered.

// defaultCompletionWait is how long completion waits, in all, unless
// Env.CompletionWait says otherwise.
const defaultCompletionWait = 2 * time.Second

// maxCandidates is the most one completion offers.
const maxCandidates = 500

// maxCompletionBody bounds an answer completion reads, in bytes.
const maxCompletionBody = 4 << 20

// maxDescription bounds a candidate's description, in columns.
const maxDescription = 60

// completionWait is how long completion waits for the store and the
// server, in all.
func (a *app) completionWait() time.Duration {
	if a.env.CompletionWait > 0 {
		return a.env.CompletionWait
	}
	return defaultCompletionWait
}

// isCompletionRequest reports whether cmd is cobra's __complete, which a
// shell runs at each Tab.
func isCompletionRequest(cmd *cobra.Command) bool {
	return cmd.Name() == cobra.ShellCompRequestCmd || cmd.Name() == cobra.ShellCompNoDescRequestCmd
}

// errNoRenew is completion's refusal to renew a sign-in: it never spends a
// refresh token.
var errNoRenew = errors.New("completion uses a fresh sign-in only")

// errNoWait is completion's refusal to wait and send a request again.
var errNoWait = errors.New("completion does not send a request again")

// freshTokens is completion's TokenSource: the stored access token while it
// has more than signin.RefreshMargin left, read once, and otherwise
// nothing. It takes no lock and never refreshes, renews or signs in, so a
// Tab can never spend a refresh token, sign anyone out or open a browser;
// the next command a person runs renews the sign-in.
type freshTokens struct {
	st   *store.Store
	now  func() time.Time
	once sync.Once
	tok  string
	err  error
}

func (f *freshTokens) Token(context.Context) (string, error) {
	f.once.Do(func() {
		t, ok, err := f.st.Load()
		switch {
		case err != nil:
			f.err = err
		case !ok:
			f.err = signin.ErrNotSignedIn
		case t.ExpiresWithin(f.now(), signin.RefreshMargin):
			f.err = errNoRenew
		default:
			f.tok = t.Access.Reveal()
		}
	})
	return f.tok, f.err
}

func (f *freshTokens) Renew(context.Context, string) (string, error) { return "", errNoRenew }

// completionClient is the client completion asks the server through, for
// the server the command line names (cmd's flags, then GRAY_SERVER, then
// config.toml, a bad one leaving none), with freshTokens and no retry; ok
// is false when there is no server, no configuration directory, or a
// GRAY_TOKEN_STORE that cannot be read.
func (a *app) completionClient(cmd *cobra.Command) (*client.Client, bool) {
	file, fileErr := a.loadFile()
	p, err := prefs.ResolveLenient(a.prefsFlags(cmd), a.env.LookupEnv, file, fileErr)
	if err != nil || p.Server == nil || a.env.ConfigDir == "" {
		return nil, false
	}
	choice := store.ChooseAuto
	if v, ok := a.env.LookupEnv(store.EnvTokenStore); ok {
		if choice, err = store.ParseChoice(v); err != nil {
			return nil, false
		}
	}
	st := store.Open(store.Options{
		ConfigDir:       a.env.ConfigDir,
		Dir:             prefs.ServerDir(a.env.ConfigDir, p.Server),
		Account:         prefs.ServerKey(p.Server),
		Keychain:        a.env.Keychain,
		Notice:          func(string) {},
		Choice:          choice,
		KeychainTimeout: a.completionWait(),
	})
	return client.New(client.Options{
		Server:         p.Server,
		Tokens:         &freshTokens{st: st, now: a.env.Now},
		Timezone:       a.env.Timezone,
		UserAgent:      a.userAgent(),
		HTTP:           a.env.HTTP,
		AttemptTimeout: a.completionWait(),
		MaxBody:        maxCompletionBody,
		Sleep:          func(context.Context, time.Duration) error { return errNoWait },
		Now:            a.env.Now,
	}), true
}

// candidate is one thing completion offers: what is typed, and a few words
// on what it is, which some shells show.
type candidate struct{ value, desc string }

// completionFunc is a completion of the server's: what it offers, given
// cmd's arguments so far, through c.
type completionFunc func(ctx context.Context, cmd *cobra.Command, c *client.Client, args []string) ([]candidate, error)

// fromServer makes f a cobra completion function: it asks the server
// through completionClient, within completionWait, and offers what f finds
// that begins with what is typed. Any failure offers nothing.
func (a *app) fromServer(f completionFunc) cobra.CompletionFunc {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
		const directive = cobra.ShellCompDirectiveNoFileComp
		c, ok := a.completionClient(cmd)
		if !ok {
			return nil, directive
		}
		parent := cmd.Context()
		if parent == nil {
			parent = context.Background()
		}
		ctx, cancel := context.WithTimeout(parent, a.completionWait())
		defer cancel()
		cs, err := f(ctx, cmd, c, args)
		if err != nil {
			return nil, directive
		}
		return offer(cs, toComplete), directive
	}
}

// offer is cs as cobra takes candidates: those whose value begins with
// typed, in any case, each once, each a value and its description split by
// one tab, at most maxCandidates. A value that is not one word every shell
// takes as it is (completionWord), or that begins like cobra's help, is
// left out (none should be: each is made safe where it is made); a
// description is cleaned to one line.
func offer(cs []candidate, typed string) []cobra.Completion {
	var out []cobra.Completion
	seen := map[string]bool{}
	for _, c := range cs {
		switch {
		case len(out) == maxCandidates:
			return out
		case seen[c.value], !completionWord(c.value), strings.HasPrefix(c.value, activeHelpMarker),
			!hasPrefixFold(c.value, typed):
			continue
		}
		seen[c.value] = true
		if d := describe(c.desc); d != "" {
			out = append(out, cobra.CompletionWithDesc(c.value, d))
			continue
		}
		out = append(out, c.value)
	}
	return out
}

// completionValue is the one form a completion's value may take: letters
// and digits of any script, and _ . / : @ % + = , - (Task 10 review, I1).
// bash's completion inserts a value as it is, unquoted, when several share
// a prefix, so a space, a quote, $( ), a backtick, ; or a brace in one
// would run as part of the command line; and ~ or a leading - would be
// read as a path or a flag.
var completionValue = regexp.MustCompile(`^[\p{L}\p{N}_./:@%+=,-]+$`)

// completionWord reports whether s may be offered as a completion's value:
// it has completionValue's form and begins with neither - nor ~.
func completionWord(s string) bool {
	return completionValue.MatchString(s) && !strings.HasPrefix(s, "-") && !strings.HasPrefix(s, "~")
}

// hasPrefixFold reports whether s begins with prefix, in any case.
func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// describe is text from the server as a candidate's description: one
// line, cleaned, runs of spaces made one, at most maxDescription columns.
func describe(s string) string {
	return strings.TrimSpace(termtext.Squeeze(termtext.CleanCut(s, maxDescription)))
}

// static offers values, which need no server.
func static(values ...string) cobra.CompletionFunc {
	return func(_ *cobra.Command, _ []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
		cs := make([]candidate, len(values))
		for i, v := range values {
			cs[i] = candidate{value: v}
		}
		return offer(cs, toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}

// nothing offers nothing, and no files.
func nothing(*cobra.Command, []string, string) ([]cobra.Completion, cobra.ShellCompDirective) {
	return nil, cobra.ShellCompDirectiveNoFileComp
}

// onlyFirst completes the first argument with f, and nothing after it.
func onlyFirst(f cobra.CompletionFunc) cobra.CompletionFunc {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nothing(cmd, args, toComplete)
		}
		return f(cmd, args, toComplete)
	}
}

// completeTaskRefs offers the tasks of the default list by short id, each
// described by its title, leaving out those already on the line.
func (a *app) completeTaskRefs(cmd *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	return a.fromServer(taskCandidates)(cmd, args, toComplete)
}

func taskCandidates(ctx context.Context, _ *cobra.Command, c *client.Client, args []string) ([]candidate, error) {
	r, err := c.ListTasks(ctx, wire.TaskListParams{})
	if err != nil {
		return nil, err
	}
	given := map[string]bool{}
	for _, a := range args {
		if ref, err := parseRef(a); err == nil {
			given[ref] = true
		}
	}
	var cs []candidate
	for _, t := range r.Value {
		ref := t.ShortID
		if parsed, err := parseRef(ref); err != nil || parsed != ref {
			ref = t.ID.String() // not a short id: the full id names the task
		}
		if given[strings.ReplaceAll(ref, "-", "")] {
			continue
		}
		cs = append(cs, candidate{value: ref, desc: t.Title})
	}
	return cs, nil
}

// completeProjects offers the caller's projects by name, or by full id
// where the name would not name that one (nameCandidates).
func (a *app) completeProjects(cmd *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	return a.fromServer(func(ctx context.Context, _ *cobra.Command, c *client.Client, _ []string) ([]candidate, error) {
		r, err := c.ListProjects(ctx, wire.ListParams{Limit: pageSize})
		if err != nil {
			return nil, err
		}
		things := make([]named, len(r.Value))
		for i, p := range r.Value {
			things[i] = named{p.ID, p.Name}
		}
		return nameCandidates(things, nil), nil
	})(cmd, args, toComplete)
}

// completeFilters offers the caller's saved filters by name, or full id,
// each described by its expression.
func (a *app) completeFilters(cmd *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	return a.fromServer(func(ctx context.Context, _ *cobra.Command, c *client.Client, _ []string) ([]candidate, error) {
		r, err := c.ListFilters(ctx, wire.ListParams{Limit: pageSize})
		if err != nil {
			return nil, err
		}
		things := make([]named, len(r.Value))
		for i, f := range r.Value {
			things[i] = named{f.ID, f.Name}
		}
		cs := nameCandidates(things, nil)
		for i := range cs {
			if cs[i].desc == "" {
				cs[i].desc = r.Value[i].Where
			}
		}
		return cs, nil
	})(cmd, args, toComplete)
}

// nameCandidates offers things by name where the name is one word that
// every shell takes as it is (completionWord) and typing it back names that
// one thing: a plain name (plainName) that no other of things shares, in
// any case, as resolveName compares them. Any other is offered by its full
// id, described by its name and, with where (nil for none), what it is in.
func nameCandidates(things []named, where []string) []candidate {
	count := map[string]int{}
	for _, t := range things {
		count[foldKey(t.name)]++
	}
	cs := make([]candidate, len(things))
	for i, t := range things {
		if plainName(t.name) && completionWord(t.name) && count[foldKey(t.name)] == 1 {
			cs[i] = candidate{value: t.name}
			continue
		}
		desc := t.name
		if where != nil {
			desc += " (in " + where[i] + ")"
		}
		cs[i] = candidate{value: t.id.String(), desc: desc}
	}
	return cs
}

// projectOnLine is the project --project names on cmd's line: its id, read
// from the list when it is given by name. given is false when the line
// names none.
func projectOnLine(ctx context.Context, cmd *cobra.Command, c *client.Client) (id uuid.UUID, given bool, err error) {
	f := cmd.Flags().Lookup(flagProject)
	if f == nil || !f.Changed {
		return uuid.Nil, false, nil
	}
	name := f.Value.String()
	if id, ok := fullID(name); ok {
		return id, true, nil
	}
	ps, err := c.ListProjects(ctx, wire.ListParams{Limit: pageSize})
	if err != nil {
		return uuid.Nil, true, err
	}
	p, err := resolveProject(ps.Value, name)
	var amb *ambiguous[wire.Project]
	if errors.As(err, &amb) && amb.exact != nil {
		// Completion only reads: the one spelled as typed.
		return amb.exact.ID, true, nil
	}
	return p.ID, true, err
}

// labelCandidates offers the labels of project id.
func labelCandidates(ctx context.Context, c *client.Client, id uuid.UUID) ([]candidate, error) {
	r, err := c.ListLabels(ctx, id, wire.ListParams{Limit: pageSize})
	if err != nil {
		return nil, err
	}
	things := make([]named, len(r.Value))
	for i, l := range r.Value {
		things[i] = named{l.ID, l.Name}
	}
	return nameCandidates(things, nil), nil
}

// newTaskLabels offers, for gray add's --label, the labels of the project
// on the line, else of the personal project.
func newTaskLabels(ctx context.Context, cmd *cobra.Command, c *client.Client, _ []string) ([]candidate, error) {
	id, given, err := projectOnLine(ctx, cmd, c)
	if err != nil {
		return nil, err
	}
	if !given {
		r, err := c.ListProjects(ctx, wire.ListParams{Limit: pageSize})
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(r.Value, func(p wire.Project) bool { return p.IsPersonal })
		if i < 0 {
			return nil, errors.New("no personal project")
		}
		id = r.Value[i].ID
	}
	return labelCandidates(ctx, c, id)
}

// taskOnLine is the task gray edit names, its first argument.
func taskOnLine(ctx context.Context, c *client.Client, args []string) (wire.Task, error) {
	if len(args) == 0 {
		return wire.Task{}, errors.New("no task on the line")
	}
	ref, err := parseRef(args[0])
	if err != nil {
		return wire.Task{}, err
	}
	r, err := c.GetTask(ctx, ref)
	return r.Value, err
}

// taskProjectLabels offers, for gray edit's --label and --add-label, the
// labels of the task's project.
func taskProjectLabels(ctx context.Context, _ *cobra.Command, c *client.Client, args []string) ([]candidate, error) {
	t, err := taskOnLine(ctx, c, args)
	if err != nil {
		return nil, err
	}
	return labelCandidates(ctx, c, t.ProjectID)
}

// taskOwnLabels offers, for gray edit's --rm-label, the task's own labels.
func taskOwnLabels(ctx context.Context, _ *cobra.Command, c *client.Client, args []string) ([]candidate, error) {
	t, err := taskOnLine(ctx, c, args)
	if err != nil {
		return nil, err
	}
	if len(t.LabelIDs) != len(t.Labels) {
		return nil, errors.New("the task's labels and their ids do not match")
	}
	things := make([]named, len(t.Labels))
	for i, name := range t.Labels {
		things[i] = named{t.LabelIDs[i], name}
	}
	return nameCandidates(things, nil), nil
}

// existingLabels offers, for gray label rename and rm, the labels of the
// project on the line, else of every project, one project at a time: a
// label whose name another shares by its id, with its project.
func existingLabels(ctx context.Context, cmd *cobra.Command, c *client.Client, _ []string) ([]candidate, error) {
	id, given, err := projectOnLine(ctx, cmd, c)
	if err != nil {
		return nil, err
	}
	if given {
		return labelCandidates(ctx, c, id)
	}
	ps, err := c.ListProjects(ctx, wire.ListParams{Limit: pageSize})
	if err != nil {
		return nil, err
	}
	var things []named
	var where []string
	for _, p := range ps.Value {
		if len(things) >= maxCandidates {
			break
		}
		r, err := c.ListLabels(ctx, p.ID, wire.ListParams{Limit: pageSize})
		if err != nil {
			return nil, err
		}
		for _, l := range r.Value {
			things = append(things, named{l.ID, l.Name})
			where = append(where, p.Name)
		}
	}
	return nameCandidates(things, where), nil
}

// addCompletions registers the completion functions on root's commands:
// on every argument that is a task reference or a project's, a label's or
// a saved filter's name, on every flag that names one, and on the
// settings' keys and values. setUp registers them only when a shell asks
// for completions, since cobra keeps a flag's function in a table of its
// own for the life of the process.
func (a *app) addCompletions(root *cobra.Command) {
	find := func(path string) *cobra.Command {
		c, _, err := root.Find(strings.Fields(path))
		if err != nil || c == root {
			return nil
		}
		return c
	}
	args := func(path string, f cobra.CompletionFunc) {
		if c := find(path); c != nil {
			c.ValidArgsFunction = f
		}
	}
	flag := func(path, name string, f cobra.CompletionFunc) {
		if c := find(path); c != nil && c.Flags().Lookup(name) != nil {
			_ = c.RegisterFlagCompletionFunc(name, f)
		}
	}
	oneRef := onlyFirst(a.completeTaskRefs)
	for _, path := range []string{"show", "edit", "skip", "reopen", "move", "comment", "comment list"} {
		args(path, oneRef)
	}
	for _, path := range []string{"done", "rm"} {
		args(path, a.completeTaskRefs)
	}
	for _, path := range []string{"project rename", "project rm"} {
		args(path, onlyFirst(a.completeProjects))
	}
	for _, path := range []string{"label rename", "label rm"} {
		args(path, onlyFirst(a.fromServer(existingLabels)))
	}
	for _, path := range []string{"filter show", "filter rm"} {
		args(path, onlyFirst(a.completeFilters))
	}
	args("settings get", onlyFirst(static(settingKeys...)))
	args("settings set", func(cmd *cobra.Command, done []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
		switch len(done) {
		case 0:
			return static(settingKeys...)(cmd, done, toComplete)
		case 1:
			if key, err := settingKey(done[0]); err == nil {
				return static(settingValues[key]...)(cmd, done, toComplete)
			}
		}
		return nothing(cmd, done, toComplete)
	})

	for _, path := range []string{"add", "edit", "list", "move", "label list", "label add", "label rename", "label rm"} {
		flag(path, flagProject, a.completeProjects)
	}
	flag("list", "filter", a.completeFilters)
	flag("add", flagLabel, a.fromServer(newTaskLabels))
	flag("edit", flagLabel, a.fromServer(taskProjectLabels))
	flag("edit", flagAddLabel, a.fromServer(taskProjectLabels))
	flag("edit", flagRmLabel, a.fromServer(taskOwnLabels))
}
