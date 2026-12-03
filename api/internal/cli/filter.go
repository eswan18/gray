package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/internal/cli/termtext"
	"github.com/eswan18/gray/api/wire"
)

// gray filter list | save NAME EXPR | show NAME | rm NAME (design 6). A
// saved filter is a name and a SQL WHERE clause over your tasks, which the
// server checks when it is saved and again each time it is used (gray ls
// --filter NAME). It is named by its name, in any case, or its full id, as
// a project is (the plan's call). save only adds a filter: a name another
// filter has is refused by the server, and gray says to remove that one
// first (gray filter rm), so nothing is replaced unawares.

// filterFieldNames are a saved filter's fields, against filter's
// arguments.
var filterFieldNames = render.FieldNames{
	{Field: "name", Shown: "NAME"},
	{Field: "where", Shown: "EXPR"},
}

func newFilterCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "filter",
		Short: "List, save, show and delete saved filters",
		Long: `List, save, show and delete saved filters. A saved filter is a name and a
filter, a SQL WHERE clause over your tasks as gray ls --where takes one
(see gray ls --help); gray ls --filter NAME lists the tasks it matches.`,
		Example: "  gray filter save weekly \"due_date < CURRENT_DATE + 7\"\n  gray filter list\n  gray ls --filter weekly",
	}
	cmd.AddCommand(newFilterListCmd(a), newFilterSaveCmd(a), newFilterShowCmd(a), newFilterRmCmd(a))
	return cmd
}

func newFilterListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List your saved filters",
		Long:    `List your saved filters: each one's name and filter.`,
		Example: "  gray filter list\n  gray filter list --json",
		Args:    noArgs("filter list"),
		RunE:    func(cmd *cobra.Command, _ []string) error { return a.filterList(cmd.Context()) },
	}
}

// filterList is gray filter list: every page of GET /filters.
func (a *app) filterList(ctx context.Context) error {
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	fs, raws, err := allPagesRaw(ctx, c.ListFilters)
	if err != nil {
		return err
	}
	if a.prefs.JSON {
		return a.jsonPages(raws)
	}
	return render.Filters(a.env.Stdout, fs, a.renderOptions(nil))
}

func newFilterSaveCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "save NAME EXPR",
		Short: "Save a filter",
		Long: `Save a filter under a name. EXPR is one argument, so quote it; it is saved
exactly as given. The server checks it now, and a filter it refuses is
shown as gray ls --where shows one, with a caret under the problem.

save only adds a filter. To change one, remove it (gray filter rm NAME)
and save it again.`,
		Example: `  gray filter save weekly "due_date < CURRENT_DATE + 7"
  gray filter save errands "'errand' = ANY(labels)"
  gray ls --filter weekly`,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 2 {
				return &UsageError{Msg: `filter save takes a name and one filter, quoted, as in: gray filter save weekly "due_date < CURRENT_DATE + 7"`}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error { return a.filterSave(cmd.Context(), args[0], args[1]) },
	}
}

// filterSave is gray filter save: one POST, never sent twice.
func (a *app) filterSave(ctx context.Context, name, where string) error {
	n, err := newName("filter", []string{name})
	if err != nil {
		return err
	}
	switch {
	case strings.TrimSpace(where) == "":
		return &UsageError{Msg: "the filter's expression is empty: give a SQL WHERE clause, as in: " +
			`gray filter save weekly "due_date < CURRENT_DATE + 7"`}
	case len(where) > maxWhereBytes:
		return &UsageError{Msg: fmt.Sprintf("the filter is %d bytes long; a filter may be at most 2,000", len(where))}
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	a.fields = filterFieldNames
	r, err := c.CreateFilter(ctx, wire.FilterCreate{Name: n, Where: where})
	if err != nil {
		return a.saveFailure(ctx, c, err, n, where)
	}
	if a.prefs.JSON {
		return render.JSON(a.env.Stdout, r.Raw)
	}
	// The undo names it by a name no other saved filter has, in any case.
	fs, lerr := allPages(ctx, c.ListFilters)
	others := make([]named, len(fs))
	for i, f := range fs {
		others[i] = named{f.ID, f.Name}
	}
	return render.Action(a.env.Stdout, render.ActionLine{Mark: render.MarkAdded, Before: "Filter", Title: r.Value.Name,
		Undo: "gray filter rm " + uniqueNameOrID(r.Value.Name, r.Value.ID, others, lerr == nil)}, a.renderOptions(nil))
}

// msgInUse is the server's word for a name another live filter has.
const msgInUse = "already in use"

// saveFailure is the error of a save the server refused: a filter it
// refuses, alone, is shown with a caret as gray ls shows one
// (showFilterError); a name in use says how to replace it; anything else
// is the server's answer, with how to check when its outcome is unknown.
func (a *app) saveFailure(ctx context.Context, c *client.Client, err error, name, where string) error {
	var api *client.APIError
	if errors.As(err, &api) && api.Code == client.CodeValidation {
		switch {
		case len(api.Fields) == 1 && len(api.Fields["where"]) > 0:
			return a.showFilterError(ctx, c, where, err)
		case slices.Contains(api.Fields["name"], msgInUse):
			return a.showWith(err, "hint: gray filter save only adds a filter; remove it first with gray filter rm "+argWord(name))
		}
	}
	return render.Unknown(err, "the filter may or may not have been saved", "gray filter list")
}

func newFilterShowCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "show NAME",
		Short: "Print a saved filter's expression",
		Long: `Print a saved filter's expression and nothing else, so that it can be used
again: gray ls --where "$(gray filter show weekly) AND priority = 1". On a
terminal it is cleaned to one line; otherwise it is exactly as saved.`,
		Example: "  gray filter show weekly\n  gray filter show weekly --json",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 1 {
				return &UsageError{Msg: "filter show takes one saved filter, by its name or id"}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error { return a.filterShow(cmd.Context(), args[0]) },
	}
}

// filterShow is gray filter show: the filter by its name (GET /filters;
// none for a full id), then GET /filters/{id}.
func (a *app) filterShow(ctx context.Context, name string) error {
	if strings.TrimSpace(name) == "" {
		return &UsageError{Msg: "give the saved filter's name or id"}
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	f, _, err := a.filterToRead(ctx, c, name)
	if err != nil {
		return err
	}
	r, err := c.GetFilter(ctx, f.ID)
	if err != nil {
		if isNotFound(err) {
			return &notFoundError{msg: fmt.Sprintf("no saved filter %s was found (see gray filter list)", quoteArg(name)), err: err}
		}
		return err
	}
	if a.prefs.JSON {
		return render.JSON(a.env.Stdout, r.Raw)
	}
	return a.printExpression(r.Value.Where)
}

// printExpression writes a saved filter's expression and a newline on
// stdout: on a terminal cleaned (render.Clean), so that nothing in it acts
// on the terminal; otherwise exactly as saved, so that $(gray filter show
// NAME) gives back the filter itself.
func (a *app) printExpression(where string) error {
	if a.env.StdoutTerminal {
		where = render.Clean(where)
	}
	if _, err := io.WriteString(a.env.Stdout, where+"\n"); err != nil {
		return fmt.Errorf("writing: %w", err)
	}
	return nil
}

func newFilterRmCmd(a *app) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "rm NAME",
		Short: "Delete a saved filter",
		Long: `Delete a saved filter, named by its name, in any case, or its full id. Your
tasks are not changed.

gray filter rm asks first, naming the filter and its expression, and only
y or yes deletes. Without a terminal to ask on, it deletes nothing unless
--yes is given.`,
		Example: "  gray filter rm weekly\n  gray filter rm --yes weekly",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 1 {
				return &UsageError{Msg: "filter rm takes one saved filter, by its name or id"}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error { return a.filterRm(cmd.Context(), args[0], yes) },
	}
	addConfirmFlags(cmd, &yes)
	return cmd
}

// filterRm is gray filter rm: the filter from the list, a full id
// included, so that the question can name it; unless yes, the question;
// then one DELETE by the full id of the filter it named, never sent twice.
func (a *app) filterRm(ctx context.Context, name string, yes bool) error {
	if strings.TrimSpace(name) == "" {
		return &UsageError{Msg: "give the saved filter's name or id"}
	}
	if err := a.mayAsk("filter "+quotedName(name), yes); err != nil {
		return err
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	fs, err := allPages(ctx, c.ListFilters)
	if err != nil {
		return err
	}
	f, err := resolveFilter(fs, name)
	if err != nil {
		return err
	}
	what := "filter " + quotedName(f.Name)
	expr := termtext.Squeeze(termtext.CleanCut(f.Where, maxNameAsked))
	ok, err := a.confirm(ctx, what, "Delete "+what+" ("+expr+")?", yes)
	if err != nil {
		return err
	}
	if !ok {
		return a.cancelled()
	}
	if err := c.DeleteFilter(ctx, f.ID); err != nil {
		if isNotFound(err) {
			err = &notFoundError{msg: fmt.Sprintf("the saved filter %s was not found: it was deleted meanwhile (see gray filter list)",
				quotedName(f.Name)), err: err}
		}
		return render.Unknown(err, "the filter may or may not have been deleted", "gray filter list")
	}
	if a.prefs.JSON {
		return nil
	}
	return render.Action(a.env.Stdout, render.ActionLine{Mark: render.MarkDeleted, Before: "Deleted filter", Title: f.Name},
		a.renderOptions(nil))
}
