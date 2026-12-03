package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/wire"
)

// gray project list | add NAME... | rename PROJECT NAME... | rm PROJECT
// (design 6). A project is named by its name, in any case, or its full id
// (resolveProject). A new name is sent as gray shows it (newName).
//
// Deleting a project is the server's soft delete of the project alone
// (ops.DeleteProject): from then on its tasks, open and completed, with
// their comments and history, and its labels are not found, as if each
// were deleted, and nothing brings them back from the command line. So
// project rm asks first, naming the project and how many open tasks go
// with it, and sends the delete by the full id of the project it named.

// projectFieldNames are a project's fields, against project's arguments.
var projectFieldNames = render.FieldNames{{Field: "name", Shown: "NAME"}}

func newProjectCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "project",
		Short: "List, add, rename and delete projects",
		Long: `List, add, rename and delete projects. A project is named by its name, in
any case, or by its full id, which gray project list shows. Your personal
project, where a task goes when no project is given, cannot be deleted.`,
		Example: "  gray project add Work\n  gray project list",
	}
	cmd.AddCommand(newProjectListCmd(a), newProjectAddCmd(a), newProjectRenameCmd(a), newProjectRmCmd(a))
	return cmd
}

func newProjectListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List your projects",
		Long: `List your projects: each one's name, "(personal)" for your personal project,
and its full id, by which a project two share a name with can be named.`,
		Example: "  gray project list\n  gray project list --json",
		Args:    noArgs("project list"),
		RunE:    func(cmd *cobra.Command, _ []string) error { return a.projectList(cmd.Context()) },
	}
}

// noArgs is the Args of a command that takes no arguments.
func noArgs(name string) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) > 0 {
			return &UsageError{Msg: fmt.Sprintf("%s takes no arguments (got %s)", name, quoteArg(strings.Join(args, " ")))}
		}
		return nil
	}
}

// projectList is gray project list: every page of GET /projects.
func (a *app) projectList(ctx context.Context) error {
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	ps, raws, err := allPagesRaw(ctx, c.ListProjects)
	if err != nil {
		return err
	}
	if a.prefs.JSON {
		return a.jsonPages(raws)
	}
	return render.Projects(a.env.Stdout, ps, a.renderOptions(nil))
}

func newProjectAddCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "add NAME...",
		Short: "Add a project",
		Long: `Add a project. Its name is the words given, joined by single spaces; runs of
spaces in it are made one, as gray shows names. A name has at most 100
characters, and two projects may share one: gray then names each by its id.`,
		Example: "  gray project add Work\n  gray project add Home Office",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				return &UsageError{Msg: "project add needs the project's name, as in: gray project add Work"}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error { return a.projectAdd(cmd.Context(), args) },
	}
}

// projectAdd is gray project add: one POST, never sent twice.
func (a *app) projectAdd(ctx context.Context, words []string) error {
	name, err := newName("project", words)
	if err != nil {
		return err
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	a.fields = projectFieldNames
	r, err := c.CreateProject(ctx, wire.ProjectCreate{Name: name})
	if err != nil {
		return render.Unknown(err, "the project may or may not have been added", "gray project list")
	}
	if a.prefs.JSON {
		return render.JSON(a.env.Stdout, r.Raw)
	}
	// The undo names it by a name no other project has, in any case.
	ps, lerr := allPages(ctx, c.ListProjects)
	others := make([]named, len(ps))
	for i, p := range ps {
		others[i] = named{p.ID, p.Name}
	}
	return render.Action(a.env.Stdout, render.ActionLine{Mark: render.MarkAdded, Before: "Project", Title: r.Value.Name,
		Undo: "gray project rm " + uniqueNameOrID(r.Value.Name, r.Value.ID, others, lerr == nil)}, a.renderOptions(nil))
}

func newProjectRenameCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "rename PROJECT NAME...",
		Short: "Rename a project",
		Long: `Rename a project, named by its name, in any case, or its full id. The new
name is the words after it, joined by single spaces.`,
		Example: "  gray project rename work Office\n  gray project rename 'home office' Home",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) < 2 {
				return &UsageError{Msg: "project rename needs the project and its new name, as in: gray project rename work Office"}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.projectRename(cmd.Context(), args[0], args[1:])
		},
	}
}

// projectRename is gray project rename: the project from the list, then
// one PATCH by its full id.
func (a *app) projectRename(ctx context.Context, project string, words []string) error {
	if strings.TrimSpace(project) == "" {
		return &UsageError{Msg: "give the project's name or id"}
	}
	name, err := newName("project", words)
	if err != nil {
		return err
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	a.fields = projectFieldNames
	p, err := a.projectFromList(ctx, c, project)
	if err != nil {
		return err
	}
	r, err := c.UpdateProject(ctx, p.ID, wire.ProjectPatch{Name: wire.Some(name)})
	if err != nil {
		return render.Unknown(uncertainOf(projectNotFound(err, p.Name)), "the project may or may not have been renamed",
			"gray project list")
	}
	if a.prefs.JSON {
		return render.JSON(a.env.Stdout, r.Raw)
	}
	return render.Action(a.env.Stdout, render.ActionLine{Mark: render.MarkEdited, Before: "Project", Title: p.Name,
		After: "→ " + projectShown(r.Value.Name)}, a.renderOptions(nil))
}

// uncertainOf is err, the error of a repeatable request, marked as leaving
// its outcome unknown when it does (uncertain), so that render.Unknown says
// what may or may not have happened and how to check.
func uncertainOf(err error) error {
	if uncertain(err) {
		return &uncertainError{err: err}
	}
	return err
}

// projectFromList is the project nameOrID names among the caller's
// projects, a full id included, so that its name is known.
func (a *app) projectFromList(ctx context.Context, c *client.Client, nameOrID string) (wire.Project, error) {
	ps, err := allPages(ctx, c.ListProjects)
	if err != nil {
		return wire.Project{}, err
	}
	return resolveProject(ps, nameOrID)
}

func newProjectRmCmd(a *app) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "rm PROJECT",
		Short: "Delete a project and everything in it",
		Long: `Delete a project, named by its name, in any case, or its full id, and with it
everything in it: its tasks, open and completed, with their comments and
history, and its labels. None of it can be brought back from the command
line.

gray project rm asks first, naming the project and how many open tasks it
has, and only y or yes deletes. Without a terminal to ask on, it deletes
nothing unless --yes is given. Your personal project cannot be deleted.`,
		Example: "  gray project rm Work\n  gray project rm --yes 3c0a0000-0000-4000-8000-000000000002",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 1 {
				return &UsageError{Msg: "project rm takes one project, by its name or id; quote a name with spaces"}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error { return a.projectRm(cmd.Context(), args[0], yes) },
	}
	addConfirmFlags(cmd, &yes)
	return cmd
}

// maxOpenCounted is how many open tasks project rm counts at most: it
// asks for one more, so that it can say there are more. A count is a task
// list, which on a large account can take the server long enough to time
// out, so it is kept small (Task 10 review, I2).
const maxOpenCounted = 100

// projectRm is gray project rm: the project from the list; unless yes, its
// open tasks counted (one GET /tasks) and the question asked; then one
// DELETE by the full id of the project the question named, never sent
// twice. Nothing is looked up again between the question and the delete.
func (a *app) projectRm(ctx context.Context, project string, yes bool) error {
	if strings.TrimSpace(project) == "" {
		return &UsageError{Msg: "give the project's name or id"}
	}
	if err := a.mayAsk("project "+quotedName(project), yes); err != nil {
		return err
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	p, err := a.projectFromList(ctx, c, project)
	if err != nil {
		return err
	}
	if p.IsPersonal {
		return fmt.Errorf("%s is your personal project, which cannot be deleted", projectShown(p.Name))
	}
	what := "project " + quotedName(p.Name)
	if !yes {
		// The count only informs the question: if it fails, for any
		// reason, the question says so, and is still asked.
		question := fmt.Sprintf("Delete %s and all its tasks (gray could not count them)?", what)
		if n, err := a.openTasks(ctx, c, p); err == nil {
			question = fmt.Sprintf("Delete %s and its %s (and any completed ones)?", what, openCount(n))
		} else if ctx.Err() != nil {
			return ctx.Err()
		}
		ok, err := a.confirm(ctx, what, question, false)
		if err != nil {
			return err
		}
		if !ok {
			return a.cancelled()
		}
	}
	if err := c.DeleteProject(ctx, p.ID); err != nil {
		return render.Unknown(projectNotFound(err, p.Name), "the project may or may not have been deleted", "gray project list")
	}
	if a.prefs.JSON {
		return nil
	}
	return render.Action(a.env.Stdout, render.ActionLine{Mark: render.MarkDeleted, Before: "Deleted project", Title: p.Name,
		After: "and its tasks"}, a.renderOptions(nil))
}

// openTasks counts p's open tasks: one GET /tasks of the tasks of p not
// completed, at most maxOpenCounted+1 of them.
func (a *app) openTasks(ctx context.Context, c *client.Client, p wire.Project) (int, error) {
	open := "completed_at IS NULL"
	r, err := c.ListTasks(ctx, wire.TaskListParams{ListParams: wire.ListParams{Limit: maxOpenCounted + 1}, Where: &open,
		ProjectID: &p.ID})
	if err != nil {
		return 0, projectNotFound(err, p.Name)
	}
	return len(r.Value), nil
}

// openCount is how a question says n open tasks, counted to at most
// maxOpenCounted+1: more than that as "more than 100".
func openCount(n int) string {
	switch {
	case n > maxOpenCounted:
		return fmt.Sprintf("more than %d open tasks", maxOpenCounted)
	case n == 1:
		return "1 open task"
	}
	return fmt.Sprintf("%d open tasks", n)
}
