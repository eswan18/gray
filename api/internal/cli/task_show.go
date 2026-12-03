package cli

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/wire"
)

func newShowCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "show [REF]",
		Short: "Show a task",
		Long: `Show one task in full: its dates, relative to your account's today; how it
repeats; its project, labels and status; when it was made and last
changed, in your account's time zone; and its description.

REF is the task's short id as gray shows it, such as a3f9, or any longer
part of its id, or the whole id. A reference that could mean two tasks is
an error that lists them.` + pickerHelp(pickShow),
		Example: "  gray show a3f9\n  gray show a3f9 --json",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 1 {
				return &UsageError{Msg: "show takes one task reference"}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error { return a.show(cmd.Context(), args) },
	}
}

// show is gray show: the reference is checked for shape before any request;
// then GET /tasks/{ref} and, for a person, GET /me beside it. With no
// reference, the picker chooses the task first (pickTask).
func (a *app) show(ctx context.Context, args []string) error {
	ref := ""
	if len(args) == 1 {
		if _, err := parseRef(args[0]); err != nil {
			return err
		}
		ref = args[0]
	}
	if err := a.needTask(args); err != nil {
		return err
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	a.fields = refFieldNames
	if ref == "" {
		t, err := a.pickTask(ctx, c, pickShow)
		if err != nil {
			return err
		}
		ref = t.ID.String()
	}
	var r client.Result[wire.Task]
	me, err := a.withMe(ctx, c, func(ctx context.Context) error {
		var err error
		r, err = a.taskByRef(ctx, c, ref)
		return err
	})
	if err != nil {
		return err
	}
	if a.prefs.JSON {
		return render.JSON(a.env.Stdout, r.Raw)
	}
	return render.Task(a.env.Stdout, r.Value, a.renderOptions(me))
}
