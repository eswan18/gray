package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/dates"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/internal/cli/termtext"
	"github.com/eswan18/gray/api/wire"
)

// gray label list [--project P] | add NAME... | rename LABEL NAME... | rm
// LABEL (design 6). A label belongs to one project, and its name is unique
// among that project's live labels, ignoring case (the server's rule,
// migration 0014; the server's refusal names the label that has it). A
// label is named
// by its name, in any case, or its full id: within --project when it is
// given; otherwise add uses the personal project, and list, rename and rm
// look in every project, one project's labels at a time, since there is no
// list of every label (Open question 5). A name in two projects is an
// error that lists both, with their projects.

// labelFieldNames are a label's fields, against label's arguments.
var labelFieldNames = render.FieldNames{{Field: "name", Shown: "NAME"}}

// msgLabelLikeADate refuses a new label name shaped like a date shortcut's
// body (dates.IsShortcutBody), in the server's words
// (rules.DateShortcutNameMessage, TestLabelNameRuleIsTheServers): in typed
// task entry, +3d is a date, so no label may be named 3d.
const msgLabelLikeADate = "a label cannot be named like a date shortcut, such as 3d or 2w " +
	"(digits and then d, w, m or y)"

// newLabelName is newName for a label, which also refuses, before any
// request, a name shaped like a date shortcut's body, as the server would.
func newLabelName(words []string) (string, error) {
	name, err := newName("label", words)
	if err != nil {
		return "", err
	}
	if dates.IsShortcutBody(name) {
		return "", &UsageError{Msg: msgLabelLikeADate}
	}
	return name, nil
}

func newLabelCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "label",
		Short: "List, add, rename and delete labels",
		Long: `List, add, rename and delete labels. A label belongs to one project and can be
put only on that project's tasks; two projects may each have a label of the
same name. A label is named by its name, in any case, or its full id, and
--project says which project's labels to look in.`,
		Example: "  gray label add errand\n  gray label list",
	}
	cmd.AddCommand(newLabelListCmd(a), newLabelAddCmd(a), newLabelRenameCmd(a), newLabelRmCmd(a))
	return cmd
}

// addLabelProjectFlag registers --project, -P, on a label command.
func addLabelProjectFlag(cmd *cobra.Command, project *string, usage string) {
	cmd.Flags().StringVarP(project, flagProject, "P", "", usage)
}

// projectGiven reads --project: whether it was given, and refuses one
// given blank.
func projectGiven(cmd *cobra.Command, project string) (bool, error) {
	if !cmd.Flags().Changed(flagProject) {
		return false, nil
	}
	if strings.TrimSpace(project) == "" {
		return false, &UsageError{Msg: "--project needs a project's name or id"}
	}
	return true, nil
}

func newLabelListCmd(a *app) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List labels, by project",
		Long: `List the labels of every project, each project's under its name, or with
--project only that project's.`,
		Example: "  gray label list\n  gray label list --project Work\n  gray label list --json",
		Args:    noArgs("label list"),
		RunE:    func(cmd *cobra.Command, _ []string) error { return a.labelList(cmd, project) },
	}
	addLabelProjectFlag(cmd, &project, "only the labels of `PROJECT`, by name or full id")
	return cmd
}

// labelsGetter is GET /projects/{id}/labels, for allPagesRaw.
func labelsGetter(c *client.Client, id uuid.UUID) func(context.Context, wire.ListParams) (client.Result[[]wire.Label], error) {
	return func(ctx context.Context, lp wire.ListParams) (client.Result[[]wire.Label], error) {
		return c.ListLabels(ctx, id, lp)
	}
}

// isNotFound reports whether err is the server's NOT_FOUND.
func isNotFound(err error) bool {
	var api *client.APIError
	return errors.As(err, &api) && api.Status == http.StatusNotFound
}

// labelList is gray label list: with --project, that project's labels;
// otherwise GET /projects and then each project's labels, one request at a
// time. With --json, one project's are the server's bytes, and every
// project's are one array of every label, each as the server sent it (the
// plan's call).
func (a *app) labelList(cmd *cobra.Command, project string) error {
	ctx := cmd.Context()
	given, err := projectGiven(cmd, project)
	if err != nil {
		return err
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	if given {
		p, err := a.projectToRead(ctx, c, project)
		if err != nil {
			return err
		}
		ls, raws, err := allPagesRaw(ctx, labelsGetter(c, p.ID))
		if err != nil {
			return projectNotFound(err, p.Name)
		}
		if a.prefs.JSON {
			return a.jsonPages(raws)
		}
		return render.Labels(a.env.Stdout, []render.LabelGroup{{Project: p.Name, Labels: ls}}, a.renderOptions(nil))
	}
	ps, err := allPages(ctx, c.ListProjects)
	if err != nil {
		return err
	}
	var groups []render.LabelGroup
	var raws [][]byte
	// Two projects of one name, in any case, are headed each with its id.
	shared := map[string]int{}
	for _, p := range ps {
		shared[foldKey(p.Name)]++
	}
	for _, p := range ps {
		ls, rs, err := allPagesRaw(ctx, labelsGetter(c, p.ID))
		switch {
		case isNotFound(err):
			continue // deleted since the list was read
		case err != nil:
			return err
		}
		heading := p.Name
		if shared[foldKey(p.Name)] > 1 {
			heading += " (" + p.ID.String() + ")"
		}
		groups = append(groups, render.LabelGroup{Project: heading, Labels: ls})
		raws = append(raws, rs...)
	}
	if a.prefs.JSON {
		all, err := spliceJSON(raws)
		if err != nil {
			return err
		}
		return render.JSON(a.env.Stdout, all)
	}
	return render.Labels(a.env.Stdout, groups, a.renderOptions(nil))
}

func newLabelAddCmd(a *app) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "add NAME...",
		Short: "Add a label to a project",
		Long: `Add a label to a project: --project's, or your personal project's. Its name
is the words given, joined by single spaces; runs of spaces in it are made
one. A project's labels have different names, of at most 100 characters.
A name cannot look like a date shortcut, digits and then d, w, m or y, such
as 3d or 2w, since +3d is a date.`,
		Example: "  gray label add errand\n  gray label add urgent --project Work",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				return &UsageError{Msg: "label add needs the label's name, as in: gray label add errand"}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error { return a.labelAdd(cmd, args, project) },
	}
	addLabelProjectFlag(cmd, &project, "the `PROJECT` to add it to, by name or full id (default: your personal project)")
	return cmd
}

// labelAdd is gray label add: the project (from GET /projects, unless it is
// given by full id), then one POST, never sent twice.
func (a *app) labelAdd(cmd *cobra.Command, words []string, project string) error {
	ctx := cmd.Context()
	name, err := newLabelName(words)
	if err != nil {
		return err
	}
	given, err := projectGiven(cmd, project)
	if err != nil {
		return err
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	a.fields = labelFieldNames
	p, ps, err := a.labelProject(ctx, c, project, given)
	if err != nil {
		return err
	}
	r, err := c.CreateLabel(ctx, p.ID, wire.LabelCreate{Name: name})
	if err != nil {
		return render.Unknown(projectNotFound(err, p.Name), "the label may or may not have been added", "gray label list")
	}
	if a.prefs.JSON {
		return render.JSON(a.env.Stdout, r.Raw)
	}
	// The undo names it by a name no other label of the project has, in
	// any case.
	ls, lerr := a.labelsOf(ctx, c, p.ID, p.Name)
	others := make([]named, len(ls))
	for i, l := range ls {
		others[i] = named{l.ID, l.Name}
	}
	return render.Action(a.env.Stdout, render.ActionLine{Mark: render.MarkAdded, Before: "Label", Title: r.Value.Name,
		After: "in " + projectShown(p.Name),
		Undo: "gray label rm " + uniqueNameOrID(r.Value.Name, r.Value.ID, others, lerr == nil) + " --" + flagProject + " " +
			projectArg(p, ps)},
		a.renderOptions(nil))
}

// labelProject is the project label add adds to: --project's, or the
// personal project. ps is every project, read to find it; nil when the
// project was given by full id, which needs no request.
func (a *app) labelProject(ctx context.Context, c *client.Client, project string, given bool) (wire.Project, []wire.Project, error) {
	if given {
		if _, ok := fullID(project); ok {
			p, err := a.project(ctx, c, project)
			return p, nil, err
		}
	}
	ps, err := allPages(ctx, c.ListProjects)
	if err != nil {
		return wire.Project{}, nil, err
	}
	if given {
		p, err := resolveProject(ps, project)
		return p, ps, err
	}
	for _, p := range ps {
		if p.IsPersonal {
			return p, ps, nil
		}
	}
	return wire.Project{}, nil, errors.New("the server marked none of your projects as your personal project; give --project")
}

// projectArg is p as a command gray prints names it with --project: by its
// name when that is plain and no other of ps has it, else by its id.
func projectArg(p wire.Project, ps []wire.Project) string {
	if ps == nil {
		return p.ID.String()
	}
	for _, o := range ps {
		if o.ID != p.ID && strings.EqualFold(nameKey(o.Name), nameKey(p.Name)) {
			return p.ID.String()
		}
	}
	return nameOrID(p.Name, p.ID)
}

func newLabelRenameCmd(a *app) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "rename LABEL NAME...",
		Short: "Rename a label",
		Long: `Rename a label, named by its name, in any case, or its full id: looked for in
--project's labels, or in every project's. The new name is the words after
it, joined by single spaces, and cannot look like a date shortcut, digits
and then d, w, m or y, such as 3d or 2w.`,
		Example: "  gray label rename errand chores\n  gray label rename errand chores --project Work",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) < 2 {
				return &UsageError{Msg: "label rename needs the label and its new name, as in: gray label rename errand chores"}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error { return a.labelRename(cmd, args[0], args[1:], project) },
	}
	addLabelProjectFlag(cmd, &project, "the `PROJECT` whose label it is, by name or full id")
	return cmd
}

// labelRename is gray label rename: the label found, then one PATCH by its
// full id.
func (a *app) labelRename(cmd *cobra.Command, label string, words []string, project string) error {
	ctx := cmd.Context()
	name, err := newLabelName(words)
	if err != nil {
		return err
	}
	given, err := projectGiven(cmd, project)
	if err != nil {
		return err
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	a.fields = labelFieldNames
	l, err := a.findLabel(ctx, c, label, project, given)
	if err != nil {
		return err
	}
	r, err := c.UpdateLabel(ctx, l.label.ID, wire.LabelPatch{Name: wire.Some(name)})
	if err != nil {
		return render.Unknown(uncertainOf(labelGone(err, l)), "the label may or may not have been renamed", "gray label list")
	}
	if a.prefs.JSON {
		return render.JSON(a.env.Stdout, r.Raw)
	}
	return render.Action(a.env.Stdout, render.ActionLine{Mark: render.MarkEdited, Before: "Label", Title: l.label.Name,
		After: "→ " + projectShown(r.Value.Name), Detail: "in " + projectShown(l.project.Name)}, a.renderOptions(nil))
}

func newLabelRmCmd(a *app) *cobra.Command {
	var project string
	var yes bool
	cmd := &cobra.Command{
		Use:   "rm LABEL",
		Short: "Delete a label",
		Long: `Delete a label, named by its name, in any case, or its full id: looked for in
--project's labels, or in every project's. It is taken off every task that
has it; the tasks stay.

gray label rm asks first, naming the label and its project, and only y or
yes deletes. Without a terminal to ask on, it deletes nothing unless --yes
is given.`,
		Example: "  gray label rm errand\n  gray label rm errand --project Work --yes",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 1 {
				return &UsageError{Msg: "label rm takes one label, by its name or id; quote a name with spaces"}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error { return a.labelRm(cmd, args[0], project, yes) },
	}
	addLabelProjectFlag(cmd, &project, "the `PROJECT` whose label it is, by name or full id")
	addConfirmFlags(cmd, &yes)
	return cmd
}

// labelRm is gray label rm: the label found; unless yes, the question; then
// one DELETE by the full id of the label the question named, never sent
// twice.
func (a *app) labelRm(cmd *cobra.Command, label, project string, yes bool) error {
	ctx := cmd.Context()
	if strings.TrimSpace(label) == "" {
		return &UsageError{Msg: "give the label's name or id"}
	}
	given, err := projectGiven(cmd, project)
	if err != nil {
		return err
	}
	asked := "label " + quotedName(label)
	if given {
		asked += " in project " + projectAsked(project)
	}
	if err := a.mayAsk(asked, yes); err != nil {
		return err
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	l, err := a.findLabel(ctx, c, label, project, given)
	if err != nil {
		return err
	}
	what := "label " + quotedName(l.label.Name) + " in project " + projectAsked(l.project.Name)
	// No count of the tasks it is on: gray has none without another
	// search, and the question is asked all the same.
	ok, err := a.confirm(ctx, what, "Delete "+what+", taking it off every task that has it?", yes)
	if err != nil {
		return err
	}
	if !ok {
		return a.cancelled()
	}
	if err := c.DeleteLabel(ctx, l.label.ID); err != nil {
		return render.Unknown(labelGone(err, l), "the label may or may not have been deleted", "gray label list")
	}
	if a.prefs.JSON {
		return nil
	}
	return render.Action(a.env.Stdout, render.ActionLine{Mark: render.MarkDeleted, Before: "Deleted label",
		Title: l.label.Name, After: "in " + projectShown(l.project.Name)}, a.renderOptions(nil))
}

// projectAsked is a project's name in a question or a message about one:
// always quoted (quotedName), so that nothing in it can seem to be part of
// the question; a name that is plain can still hold a quote and look like
// an answer (Task 10 review, M2).
func projectAsked(name string) string { return quotedName(name) }

// labelGone says, of the server's NOT_FOUND to a request on l by its id,
// that the label is gone: deleted, or its project deleted, since it was
// found. Any other error is returned as it is.
func labelGone(err error, l labelIn) error {
	if isNotFound(err) {
		return &notFoundError{msg: fmt.Sprintf("the label %s in project %s was not found: it was deleted meanwhile "+
			"(see gray label list)", quotedName(l.label.Name), projectAsked(l.project.Name)), err: err}
	}
	return err
}

// labelIn is a label and the project it belongs to.
type labelIn struct {
	label   wire.Label
	project wire.Project
}

// findLabel finds the label nameOrID names, by its name in any case or
// its full id: among the labels of project when given (its name or full
// id), else among every project's, read one project at a time. A label of
// another project than the one given is never found. None, or several,
// is an error: several are listed by id, each with its project.
func (a *app) findLabel(ctx context.Context, c *client.Client, nameOrID, project string, given bool) (labelIn, error) {
	var ps []wire.Project
	if given {
		p, err := a.project(ctx, c, project)
		if err != nil {
			return labelIn{}, err
		}
		ps = []wire.Project{p}
	} else {
		var err error
		if ps, err = allPages(ctx, c.ListProjects); err != nil {
			return labelIn{}, err
		}
	}
	var all []labelIn
	for _, p := range ps {
		ls, err := a.labelsOf(ctx, c, p.ID, p.Name)
		switch {
		case !given && isNotFound(err):
			continue // deleted since the list was read
		case err != nil:
			return labelIn{}, err
		}
		for _, l := range ls {
			all = append(all, labelIn{label: l, project: p})
		}
	}
	things := make([]named, len(all))
	for i, l := range all {
		things[i] = named{l.label.ID, l.label.Name}
	}
	i, candidates := resolveName(things, nameOrID)
	where := "any project"
	if given {
		where = "project " + projectShown(ps[0].Name)
	}
	switch {
	case i >= 0:
		return all[i], nil
	case len(candidates) == 0:
		if id, ok := fullID(nameOrID); ok {
			if given {
				return labelIn{}, fmt.Errorf("no label of %s has the id %s (see gray label list)", where, id)
			}
			return labelIn{}, fmt.Errorf("no label has the id %s (see gray label list)", id)
		}
		return labelIn{}, fmt.Errorf("no label named %s in %s (see gray label list)", quoteArg(strings.TrimSpace(nameOrID)), where)
	}
	items := make([]string, len(candidates))
	for k, ci := range candidates {
		items[k] = all[ci].label.ID.String() + "  " + termtext.Squeeze(termtext.CleanCut(all[ci].label.Name, maxProjectShown)) +
			"  (in " + projectShown(all[ci].project.Name) + ")"
	}
	msg := fmt.Sprintf("%d labels are named %s, in any case; give --%s, or the label's id", len(candidates),
		quoteArg(strings.TrimSpace(nameOrID)), flagProject)
	if given {
		msg = fmt.Sprintf("%d labels in %s are named %s, in any case; give one by its id", len(candidates), where,
			quoteArg(strings.TrimSpace(nameOrID)))
	}
	return labelIn{}, &render.ListError{Message: msg, Items: items}
}
