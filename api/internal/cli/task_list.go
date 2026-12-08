package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/wire"
)

// The task list's limits (api/CLAUDE.md, "Server"): a list gives 200 tasks
// unless asked for up to 1000, and a filter is at most 2,000 bytes.
const (
	defaultListLimit = 200
	maxListLimit     = 1000
	maxWhereBytes    = 2000
)

// listExamples are the examples list's help shows, each a command's
// arguments after "gray". The end-to-end tests run every one against the
// real server, so the help cannot show one it refuses.
func listExamples() [][]string {
	return [][]string{
		{"ls", "--where", "priority = 1"},
		{"ls", "--where", "due_date <= CURRENT_DATE + 7"},
		{"ls", "--where", "title ILIKE '%milk%'"},
		{"ls", "--where", "'errand' = ANY(labels) AND NOT is_overdue"},
		{"ls", "--where", "lower(title) < 'm' AND completed_at IS NULL"},
		{"ls", "--all", "--sort", "created_at", "--desc", "--limit", "20"},
	}
}

func newListCmd(a *app) *cobra.Command {
	var o listOptions
	var examples []string
	for _, ex := range listExamples() {
		examples = append(examples, "  gray "+shellLine(ex))
	}
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List tasks",
		Long: `List tasks. With no flags, the server's default list: the tasks that are
ready and not completed, by due date and time, a day's untimed tasks after
its timed ones, then by priority. Each line is a task: its short id,
its title, ` + render.NoteMark + ` when it has a note (gray show prints it), its priority, its
due date, ` + render.RepeatMark + ` when it repeats, and its labels.

--where takes a filter, a SQL WHERE clause over your tasks, whose columns
are id, title, description, project, labels, priority, due_date, due_time,
is_overdue, is_ready, is_recurring, completed_at, created_at and
updated_at. --filter takes a filter you saved (gray filter save), --all
lists every task, and --project keeps one project's tasks. A filter is at
most 2,000 bytes. Three things are easy to get wrong:

  LIKE and ILIKE match patterns; regular expressions (~, ~*, SIMILAR TO) are not available.
  Text compares in byte order, not your language's: "B" < "a"; use lower(title) to ignore case.
  Dates are the account's: CURRENT_DATE is today in your Gray timezone.

A list shows at most 200 tasks unless --limit asks for more, up to 1000,
and says so on standard error when there may be more.`,
		Example: strings.Join(examples, "\n"),
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return &UsageError{Msg: fmt.Sprintf("list takes no arguments (got %s); give a filter with --where",
					quoteArg(strings.Join(args, " ")))}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error { return a.list(cmd, &o) },
	}
	fs := cmd.Flags()
	fs.StringVar(&o.where, "where", "", "a filter, a SQL WHERE `CLAUSE` over your tasks (see above)")
	fs.StringVar(&o.filter, "filter", "", "a saved filter, by `NAME` or full id")
	fs.BoolVar(&o.all, "all", false, "every task: --where true")
	fs.StringVarP(&o.project, "project", "P", "", "only the tasks of `PROJECT`, by name or full id")
	fs.StringVar(&o.sort, "sort", "", "sort by `KEY`: due_date, priority, title, created_at, updated_at or completed_at")
	fs.BoolVar(&o.desc, "desc", false, "sort in descending order")
	fs.StringVar(&o.limit, "limit", "", "show at most `N` tasks, from 1 to 1000 (default 200)")
	return cmd
}

// listOptions are list's flags.
type listOptions struct {
	where, filter, project, sort, limit string
	all, desc                           bool
}

// list is gray list: names are resolved first (a saved filter, a project),
// then the list and, for a person, GET /me beside it. A filter the server
// refuses is shown with a caret under where it went wrong.
func (a *app) list(cmd *cobra.Command, o *listOptions) error {
	ctx := cmd.Context()
	changed := cmd.Flags().Changed
	given := 0
	for _, f := range []string{"where", "filter", "all"} {
		if changed(f) {
			given++
		}
	}
	switch {
	case given > 1:
		return &UsageError{Msg: "give one of --where, --filter and --all, not more"}
	case changed("where") && strings.TrimSpace(o.where) == "":
		return &UsageError{Msg: "--where needs a filter; to list every task, give --all"}
	case len(o.where) > maxWhereBytes:
		return &UsageError{Msg: fmt.Sprintf("--where is %d bytes long; a filter may be at most 2,000", len(o.where))}
	case changed("filter") && strings.TrimSpace(o.filter) == "":
		return &UsageError{Msg: "--filter needs a saved filter's name or id"}
	case changed("project") && strings.TrimSpace(o.project) == "":
		return &UsageError{Msg: "--project needs a project's name or id"}
	}
	limit := defaultListLimit
	p := wire.TaskListParams{ListParams: wire.ListParams{Sort: o.sort}}
	if changed("limit") {
		n, err := strconv.Atoi(strings.TrimSpace(o.limit))
		if err != nil || n < 1 || n > maxListLimit {
			return &UsageError{Msg: fmt.Sprintf("--limit %s: give a whole number from 1 to %d", quoteArg(o.limit), maxListLimit)}
		}
		limit, p.Limit = n, n
	}
	if o.desc {
		p.Order = "desc"
	}
	switch {
	case o.all:
		all := "true"
		p.Where = &all
	case changed("where"):
		where := o.where
		p.Where = &where
	}

	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	a.fields = listFieldNames
	var saved wire.SavedFilter
	known := false
	if changed("filter") {
		if saved, known, err = a.filterToRead(ctx, c, o.filter); err != nil {
			return err
		}
		p.FilterID = &saved.ID
	}
	if changed("project") {
		project, err := a.projectToRead(ctx, c, o.project)
		if err != nil {
			return err
		}
		p.ProjectID = &project.ID
	}

	var r client.Result[[]wire.Task]
	me, err := a.withMe(ctx, c, func(ctx context.Context) error {
		var err error
		r, err = c.ListTasks(ctx, p)
		return err
	})
	if err != nil {
		return a.listFailure(ctx, c, err, p, saved, known)
	}
	if a.prefs.JSON {
		err = render.JSON(a.env.Stdout, r.Raw)
	} else {
		err = render.Tasks(a.env.Stdout, r.Value, a.renderOptions(me))
	}
	if err != nil {
		return err
	}
	if len(r.Value) >= limit {
		a.notice(fullPage(limit))
	}
	return nil
}

// fullPage is the notice of a list that gave as many tasks as it could:
// there may be more.
func fullPage(limit int) string {
	if limit >= maxListLimit {
		return fmt.Sprintf("Showing the first %d tasks, the most a list gives; narrow the filter.", limit)
	}
	return fmt.Sprintf("Showing the first %d tasks; use --limit (up to %d) or narrow the filter.", limit, maxListLimit)
}

// listFailure is the error of a list the server refused. A refused filter,
// given with --where or saved, is shown with a caret where the server can
// say where it went wrong (showFilterError); anything else is returned as
// it is.
func (a *app) listFailure(ctx context.Context, c *client.Client, err error, p wire.TaskListParams,
	saved wire.SavedFilter, known bool) error {
	var api *client.APIError
	switch {
	case !errors.As(err, &api):
		return err
	case api.Status == http.StatusNotFound && p.ProjectID != nil:
		// GET /tasks finds nothing but the project and the saved filter:
		// a project or filter given by an id that is not the caller's.
		return projectNotFound(err, p.ProjectID.String())
	case api.Status == http.StatusNotFound && p.FilterID != nil:
		return &notFoundError{msg: fmt.Sprintf("no saved filter %s was found (see gray filter list)",
			quoteArg(p.FilterID.String())), err: err}
	case api.Code != client.CodeValidation:
		return err
	}
	switch {
	case len(api.Fields["where"]) > 0 && p.Where != nil:
		return a.showFilterError(ctx, c, *p.Where, err)
	case len(api.Fields["filter_id"]) > 0 && p.FilterID != nil:
		if !known {
			f, ferr := c.GetFilter(ctx, *p.FilterID)
			if ferr != nil {
				return err
			}
			saved = f.Value
		}
		return a.filterCaret(ctx, c, saved.Where, "the saved filter "+quoteArg(saved.Name)+": ", err)
	}
	return err
}

// showFilterError draws the caret for a filter refusal: it asks POST
// /filters/validate where in expr the server finds the problem (the
// plan's call, now the ruling), and when it says, writes expr's line, a
// caret under that column, the message and any hint on stderr, and returns
// err marked as shown. Otherwise, or when validate cannot answer, it
// returns err for Run to show as the server said it.
func (a *app) showFilterError(ctx context.Context, c *client.Client, expr string, err error) error {
	return a.filterCaret(ctx, c, expr, "", err)
}

// filterCaret is showFilterError with prefix before the message.
func (a *app) filterCaret(ctx context.Context, c *client.Client, expr, prefix string, err error) error {
	v, verr := c.ValidateFilter(ctx, expr)
	if verr != nil || v.Value.Valid || v.Value.Error == nil || v.Value.Error.Position == nil || *v.Value.Error.Position <= 0 {
		return err
	}
	var b strings.Builder
	if werr := render.FilterCaretWidth(&b, expr, *v.Value.Error.Position, prefix+v.Value.Error.Message, a.env.ErrWidth); werr != nil {
		return err
	}
	for _, h := range filterHints(v.Value.Error.Message) {
		b.WriteString("hint: " + h + "\n")
	}
	if _, werr := a.env.Stderr.Write([]byte(b.String())); werr != nil {
		return err
	}
	return &shownError{err: err}
}

// filterHints are a line or two for the refusals a person meets most: a
// regular expression, which filters do not take, and the order of text,
// which is by code point.
func filterHints(message string) []string {
	m := strings.ToLower(message)
	var hints []string
	if strings.Contains(m, "regular expression") || strings.Contains(m, "similar to") {
		hints = append(hints, `LIKE and ILIKE match patterns: title ILIKE '%milk%' finds "milk" anywhere in the title, in any case.`)
	}
	if strings.Contains(m, "collate") || strings.Contains(m, "code point") {
		hints = append(hints, `Text compares by code point, so "B" < "a"; compare lower(title) to ignore case.`)
	}
	return hints
}

// shellLine is args as one line a person can paste into a POSIX shell:
// each word as it is when that is safe, else in double quotes when nothing
// in it is special inside them, else in single quotes.
func shellLine(args []string) string {
	words := make([]string, len(args))
	for i, w := range args {
		switch {
		case safeWord.MatchString(w):
			words[i] = w
		case !strings.ContainsAny(w, "\"$`\\!"):
			words[i] = `"` + w + `"`
		default:
			words[i] = shellWord(w)
		}
	}
	return strings.Join(words, " ")
}
