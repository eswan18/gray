package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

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

A repeating task also shows its track record: how many of its occurrences
were done, skipped and missed in the last 30 and 365 days, counted since
the task was made or since how it repeats last changed. Skipped is your
own skip; missed is a date that passed with neither, because the task
moved on to its next occurrence by itself, expired, or was done late and
jumped the dates between. Beneath the counts, its last 14 occurrences,
oldest first: ✓ done, ↷ skipped, ◦ missed. With --json, the task has one
more member, track_record: the record as the server gives it, or null for
a task that does not repeat.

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
// then GET /tasks/{ref} and, for a person, GET /me beside it; and, for a
// repeating task, GET /tasks/{id}/record after the task, while GET /me may
// still be on its way, so that a one-off costs no more than before. With
// no reference, the picker chooses the task first (pickTask).
//
// A record that cannot be read does not hide the task: it is shown, and
// the failure is the command's, one line on stderr and exit status 1. With
// --json nothing is printed then, so that a script never reads a task
// whose record is missing as a task that does not repeat.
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
	var rec *client.Result[wire.TrackRecord]
	var recErr error
	me, err := a.withMe(ctx, c, func(ctx context.Context) error {
		var err error
		r, err = a.taskByRef(ctx, c, ref)
		if err != nil || r.Value.RRule == nil {
			return err
		}
		// By the task's whole id, which a task made meanwhile cannot make
		// ambiguous, as its short id can.
		got, err := c.TaskRecord(ctx, strings.ReplaceAll(r.Value.ID.String(), "-", ""))
		if err != nil {
			recErr = recordError(err)
			return nil
		}
		rec = &got
		return nil
	})
	if err != nil {
		return err
	}
	if a.prefs.JSON {
		if recErr != nil {
			return recErr
		}
		out, err := withTrackRecord(r.Raw, rec)
		if err != nil {
			return err
		}
		return render.JSON(a.env.Stdout, out)
	}
	o := a.renderOptions(me)
	if err := render.Task(a.env.Stdout, r.Value, o); err != nil {
		return err
	}
	if recErr != nil {
		return recErr
	}
	if rec == nil {
		return nil
	}
	return render.TrackRecord(a.env.Stdout, r.Value, rec.Value, o)
}

// recordError is a track record gray show could not read, as it reports
// it after the task: one line, the server's message and, for a server
// error, its request id. NOT_FOUND for a task just found is a server that
// has no such route, older than this gray, or the task deleted in
// between. Anything but the server's answer (no answer, an interruption)
// is wrapped, so that Run reports it as it reports any other.
func recordError(err error) error {
	const failed = "the track record could not be read: "
	var api *client.APIError
	switch {
	case !errors.As(err, &api) || api.SignInRejected():
		return fmt.Errorf(failed+"%w", err)
	case api.Code == client.CodeNotFound:
		return errors.New(failed + "the server has none for this task (it may be older than this gray)")
	case api.Status >= 500 && api.RequestID != "":
		return errors.New(failed + api.Error() + " (request id " + api.RequestID + ")")
	}
	return errors.New(failed + api.Error())
}

// withTrackRecord is task, a task as the server sent it, a JSON object,
// with one more member, track_record: rec's bytes as the server sent
// them, or null when there is none. Every member the server sent stays as
// it was, byte for byte; a task that already has a track_record is left
// as it is.
func withTrackRecord(task []byte, rec *client.Result[wire.TrackRecord]) ([]byte, error) {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(task, &members); err != nil {
		return nil, fmt.Errorf("reading the server's task: %w", err)
	}
	if _, ok := members["track_record"]; ok {
		return task, nil
	}
	value := []byte("null")
	if rec != nil {
		value = bytes.TrimSpace(rec.Raw)
		if !json.Valid(value) {
			return nil, errors.New("reading the server's track record: it is not JSON")
		}
	}
	body := bytes.TrimSpace(task)
	body = bytes.TrimSpace(body[:len(body)-1]) // the object's closing brace
	out := append([]byte{}, body...)
	if len(members) > 0 {
		out = append(out, ',')
	}
	out = append(out, `"track_record":`...)
	out = append(out, value...)
	return append(out, '}'), nil
}
