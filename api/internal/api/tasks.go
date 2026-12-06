package api

import (
	"fmt"
	"net/http"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/httpx"
	"github.com/eswan18/gray/api/wire"
)

// The parameters of GET /api/v1/tasks besides a list's own.
var taskListParamNames = append([]string{"where", "filter_id", "project_id", "q"}, listParamNames...)

// listTasks is GET /api/v1/tasks: the tasks a filter matches (design 7.3):
// where, a filter expression, or filter_id, a saved filter, or neither for
// the default list; or, with q, the tasks whose title contains it (web
// design 8.3); project_id keeps one project's tasks.
func (s *server) listTasks() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		values, err := query(r, taskListParamNames...)
		if err != nil {
			return err
		}
		fields := map[string][]string{}
		p := wire.TaskListParams{ListParams: wire.ListParams(listParams(values, fields))}
		if where, present := values["where"]; present {
			if len(where[0]) > maxWhereBytes {
				fields["where"] = append(fields["where"], fmt.Sprintf("where must be at most %d bytes", maxWhereBytes))
			}
			p.Where = &where[0]
		}
		if q, present := values["q"]; present {
			p.Q = &q[0]
		}
		p.FilterID = queryID(values, "filter_id", fields)
		p.ProjectID = queryID(values, "project_id", fields)
		if len(fields) > 0 {
			return httpx.Validation(msgInvalidParams, fields)
		}
		tasks, err := s.ops.ListTasks(r.Context(), user, p)
		if err != nil {
			return err
		}
		return list(w, r, tasks)
	})
}

// createTask is POST /api/v1/tasks.
func (s *server) createTask() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		var in wire.TaskCreate
		if err := noQueryAndBody(r, &in); err != nil {
			return err
		}
		t, err := s.ops.CreateTask(r.Context(), user, in)
		if err != nil {
			return err
		}
		return ok(w, r, t)
	})
}

// getTask is GET /api/v1/tasks/{ref}. Every task route takes ref as ops
// does: a full id, or a prefix of one such as the task's short id.
func (s *server) getTask() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		if err := noQuery(r); err != nil {
			return err
		}
		t, err := s.ops.GetTask(r.Context(), user, taskRef(r))
		if err != nil {
			return err
		}
		return ok(w, r, t)
	})
}

// updateTask is PATCH /api/v1/tasks/{ref}: each member absent (unchanged),
// null (cleared) or a value.
func (s *server) updateTask() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		var patch wire.TaskPatch
		if err := noQueryAndBody(r, &patch); err != nil {
			return err
		}
		t, err := s.ops.UpdateTask(r.Context(), user, taskRef(r), patch)
		if err != nil {
			return err
		}
		return ok(w, r, t)
	})
}

// deleteTask is DELETE /api/v1/tasks/{ref}, a soft delete.
func (s *server) deleteTask() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		if err := noQuery(r); err != nil {
			return err
		}
		if err := noBody(r); err != nil {
			return err
		}
		if _, err := s.ops.DeleteTask(r.Context(), user, taskRef(r)); err != nil {
			return err
		}
		return noContent(w)
	})
}

// completeTask is POST /api/v1/tasks/{ref}/complete. The body may be left
// out; occurrence_date, when given, must be the task's due date.
func (s *server) completeTask() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		var in wire.CompleteRequest
		if err := noQuery(r); err != nil {
			return err
		}
		if err := optionalBody(r, &in); err != nil {
			return err
		}
		t, err := s.ops.CompleteTask(r.Context(), user, taskRef(r), in)
		if err != nil {
			return err
		}
		return ok(w, r, t)
	})
}

// skipTask is POST /api/v1/tasks/{ref}/skip, for a repeating task. Its body
// is complete's.
func (s *server) skipTask() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		var in wire.CompleteRequest
		if err := noQuery(r); err != nil {
			return err
		}
		if err := optionalBody(r, &in); err != nil {
			return err
		}
		t, err := s.ops.SkipTask(r.Context(), user, taskRef(r), in)
		if err != nil {
			return err
		}
		return ok(w, r, t)
	})
}

// reopenTask is POST /api/v1/tasks/{ref}/reopen. It takes no body, or {}.
func (s *server) reopenTask() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		if err := noQuery(r); err != nil {
			return err
		}
		if err := noBody(r); err != nil {
			return err
		}
		t, err := s.ops.ReopenTask(r.Context(), user, taskRef(r))
		if err != nil {
			return err
		}
		return ok(w, r, t)
	})
}

// moveTask is POST /api/v1/tasks/{ref}/move: it answers the moved task and
// the names of the labels the move took off it.
func (s *server) moveTask() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		var in wire.MoveRequest
		if err := noQueryAndBody(r, &in); err != nil {
			return err
		}
		moved, err := s.ops.MoveTask(r.Context(), user, taskRef(r), in)
		if err != nil {
			return err
		}
		return ok(w, r, moved)
	})
}

// msgLabelIDsRequired refuses a PUT of a task's labels without label_ids.
const msgLabelIDsRequired = "label_ids is required; use [] to remove every label"

// setTaskLabels is PUT /api/v1/tasks/{ref}/labels: the task's labels,
// exactly. label_ids must be present and not null, so that a body that
// forgot it cannot remove every label.
func (s *server) setTaskLabels() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		var in wire.TaskLabelsRequest
		if err := noQueryAndBody(r, &in); err != nil {
			return err
		}
		if in.LabelIDs == nil {
			return httpx.Validation("Invalid request", map[string][]string{"label_ids": {msgLabelIDsRequired}})
		}
		t, err := s.ops.SetTaskLabels(r.Context(), user, taskRef(r), in.LabelIDs)
		if err != nil {
			return err
		}
		return ok(w, r, t)
	})
}

// taskRecord is GET /api/v1/tasks/{ref}/record: a repeating task's track
// record. It takes no query string.
func (s *server) taskRecord() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		if err := noQuery(r); err != nil {
			return err
		}
		rec, err := s.ops.TaskRecord(r.Context(), user, taskRef(r))
		if err != nil {
			return err
		}
		return ok(w, r, rec)
	})
}

// listTaskEvents is GET /api/v1/tasks/{ref}/events: the task's history,
// newest first by default.
func (s *server) listTaskEvents() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		lp, err := listQuery(r)
		if err != nil {
			return err
		}
		events, err := s.ops.ListTaskEvents(r.Context(), user, taskRef(r), lp)
		if err != nil {
			return err
		}
		return list(w, r, events)
	})
}
