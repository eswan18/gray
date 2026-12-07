package client

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/wire"
)

// One method per route the CLI uses (server design 7.2). Each declares its
// kind: read (a GET), repeatable, or once (see kind).

const api = "/api/v1"

// PublicConfig is GET /api/v1/config, which needs no sign-in: it sends no
// token and never asks the TokenSource.
func (c *Client) PublicConfig(ctx context.Context) (Result[wire.PublicConfig], error) {
	return do[wire.PublicConfig](ctx, c, call{method: http.MethodGet, path: api + "/config", kind: read, public: true})
}

// Me is GET /api/v1/me.
func (c *Client) Me(ctx context.Context) (Result[wire.User], error) {
	return do[wire.User](ctx, c, call{method: http.MethodGet, path: api + "/me", kind: read})
}

// UpdateMe is PATCH /api/v1/me.
func (c *Client) UpdateMe(ctx context.Context, p wire.UserPatch) (Result[wire.User], error) {
	return withBody[wire.User](ctx, c, call{method: http.MethodPatch, path: api + "/me", kind: repeatable}, p)
}

// ListProjects is GET /api/v1/projects.
func (c *Client) ListProjects(ctx context.Context, lp wire.ListParams) (Result[[]wire.Project], error) {
	return do[[]wire.Project](ctx, c, call{method: http.MethodGet, path: api + "/projects", query: listQuery(lp), kind: read})
}

// CreateProject is POST /api/v1/projects.
func (c *Client) CreateProject(ctx context.Context, in wire.ProjectCreate) (Result[wire.Project], error) {
	return withBody[wire.Project](ctx, c, call{method: http.MethodPost, path: api + "/projects", kind: once}, in)
}

// UpdateProject is PATCH /api/v1/projects/{id}.
func (c *Client) UpdateProject(ctx context.Context, id uuid.UUID, p wire.ProjectPatch) (Result[wire.Project], error) {
	return withBody[wire.Project](ctx, c, call{method: http.MethodPatch, path: projectPath(id), kind: repeatable}, p)
}

// DeleteProject is DELETE /api/v1/projects/{id}.
func (c *Client) DeleteProject(ctx context.Context, id uuid.UUID) error {
	return c.remove(ctx, projectPath(id))
}

// ListLabels is GET /api/v1/projects/{id}/labels.
func (c *Client) ListLabels(ctx context.Context, projectID uuid.UUID, lp wire.ListParams) (Result[[]wire.Label], error) {
	return do[[]wire.Label](ctx, c, call{method: http.MethodGet, path: projectPath(projectID) + "/labels",
		query: listQuery(lp), kind: read})
}

// CreateLabel is POST /api/v1/projects/{id}/labels.
func (c *Client) CreateLabel(ctx context.Context, projectID uuid.UUID, in wire.LabelCreate) (Result[wire.Label], error) {
	return withBody[wire.Label](ctx, c, call{method: http.MethodPost, path: projectPath(projectID) + "/labels", kind: once}, in)
}

// UpdateLabel is PATCH /api/v1/labels/{id}.
func (c *Client) UpdateLabel(ctx context.Context, id uuid.UUID, p wire.LabelPatch) (Result[wire.Label], error) {
	return withBody[wire.Label](ctx, c, call{method: http.MethodPatch, path: labelPath(id), kind: repeatable}, p)
}

// DeleteLabel is DELETE /api/v1/labels/{id}.
func (c *Client) DeleteLabel(ctx context.Context, id uuid.UUID) error {
	return c.remove(ctx, labelPath(id))
}

// ListTasks is GET /api/v1/tasks.
func (c *Client) ListTasks(ctx context.Context, p wire.TaskListParams) (Result[[]wire.Task], error) {
	return do[[]wire.Task](ctx, c, call{method: http.MethodGet, path: api + "/tasks", query: taskQuery(p), kind: read})
}

// CreateTask is POST /api/v1/tasks.
func (c *Client) CreateTask(ctx context.Context, in wire.TaskCreate) (Result[wire.Task], error) {
	return withBody[wire.Task](ctx, c, call{method: http.MethodPost, path: api + "/tasks", kind: once}, in)
}

// GetTask is GET /api/v1/tasks/{ref}.
func (c *Client) GetTask(ctx context.Context, ref string) (Result[wire.Task], error) {
	path, err := taskPath(ref, "")
	if err != nil {
		return Result[wire.Task]{}, err
	}
	return do[wire.Task](ctx, c, call{method: http.MethodGet, path: path, kind: read})
}

// UpdateTask is PATCH /api/v1/tasks/{ref}.
func (c *Client) UpdateTask(ctx context.Context, ref string, p wire.TaskPatch) (Result[wire.Task], error) {
	path, err := taskPath(ref, "")
	if err != nil {
		return Result[wire.Task]{}, err
	}
	return withBody[wire.Task](ctx, c, call{method: http.MethodPatch, path: path, kind: repeatable}, p)
}

// DeleteTask is DELETE /api/v1/tasks/{ref}.
func (c *Client) DeleteTask(ctx context.Context, ref string) error {
	path, err := taskPath(ref, "")
	if err != nil {
		return err
	}
	return c.remove(ctx, path)
}

// CompleteTask is POST /api/v1/tasks/{ref}/complete. It is repeatable only
// with an OccurrenceDate, which the server holds to the task's current due
// date, so that sending it twice completes nothing more; without one it is
// not repeated after TIMEOUT.
func (c *Client) CompleteTask(ctx context.Context, ref string, in wire.CompleteRequest) (Result[wire.Task], error) {
	return c.occurrence(ctx, ref, "/complete", in)
}

// SkipTask is POST /api/v1/tasks/{ref}/skip, repeatable as CompleteTask is.
func (c *Client) SkipTask(ctx context.Context, ref string, in wire.CompleteRequest) (Result[wire.Task], error) {
	return c.occurrence(ctx, ref, "/skip", in)
}

func (c *Client) occurrence(ctx context.Context, ref, action string, in wire.CompleteRequest) (Result[wire.Task], error) {
	path, err := taskPath(ref, action)
	if err != nil {
		return Result[wire.Task]{}, err
	}
	k := once
	if in.OccurrenceDate != nil {
		k = repeatable
	}
	return withBody[wire.Task](ctx, c, call{method: http.MethodPost, path: path, kind: k}, in)
}

// ReopenTask is POST /api/v1/tasks/{ref}/reopen, with no body.
func (c *Client) ReopenTask(ctx context.Context, ref string) (Result[wire.Task], error) {
	path, err := taskPath(ref, "/reopen")
	if err != nil {
		return Result[wire.Task]{}, err
	}
	return do[wire.Task](ctx, c, call{method: http.MethodPost, path: path, kind: once})
}

// MoveTask is POST /api/v1/tasks/{ref}/move.
func (c *Client) MoveTask(ctx context.Context, ref string, in wire.MoveRequest) (Result[wire.MoveResult], error) {
	path, err := taskPath(ref, "/move")
	if err != nil {
		return Result[wire.MoveResult]{}, err
	}
	return withBody[wire.MoveResult](ctx, c, call{method: http.MethodPost, path: path, kind: once}, in)
}

// SetTaskLabels is PUT /api/v1/tasks/{ref}/labels: the task's labels,
// exactly. A nil ids sends [], which removes every label; label_ids is never
// sent as null, which the server refuses.
func (c *Client) SetTaskLabels(ctx context.Context, ref string, ids []uuid.UUID) (Result[wire.Task], error) {
	path, err := taskPath(ref, "/labels")
	if err != nil {
		return Result[wire.Task]{}, err
	}
	if ids == nil {
		ids = []uuid.UUID{}
	}
	return withBody[wire.Task](ctx, c, call{method: http.MethodPut, path: path, kind: repeatable},
		wire.TaskLabelsRequest{LabelIDs: ids})
}

// ListComments is GET /api/v1/tasks/{ref}/comments.
func (c *Client) ListComments(ctx context.Context, ref string, lp wire.ListParams) (Result[[]wire.Comment], error) {
	path, err := taskPath(ref, "/comments")
	if err != nil {
		return Result[[]wire.Comment]{}, err
	}
	return do[[]wire.Comment](ctx, c, call{method: http.MethodGet, path: path, query: listQuery(lp), kind: read})
}

// CreateComment is POST /api/v1/tasks/{ref}/comments.
func (c *Client) CreateComment(ctx context.Context, ref string, in wire.CommentCreate) (Result[wire.Comment], error) {
	path, err := taskPath(ref, "/comments")
	if err != nil {
		return Result[wire.Comment]{}, err
	}
	return withBody[wire.Comment](ctx, c, call{method: http.MethodPost, path: path, kind: once}, in)
}

// ListTaskEvents is GET /api/v1/tasks/{ref}/events: the task's history,
// newest first unless lp says otherwise.
func (c *Client) ListTaskEvents(ctx context.Context, ref string, lp wire.ListParams) (Result[[]wire.TaskEvent], error) {
	path, err := taskPath(ref, "/events")
	if err != nil {
		return Result[[]wire.TaskEvent]{}, err
	}
	return do[[]wire.TaskEvent](ctx, c, call{method: http.MethodGet, path: path, query: listQuery(lp), kind: read})
}

// TaskRecord is GET /api/v1/tasks/{ref}/record: a repeating task's track
// record.
func (c *Client) TaskRecord(ctx context.Context, ref string) (Result[wire.TrackRecord], error) {
	path, err := taskPath(ref, "/record")
	if err != nil {
		return Result[wire.TrackRecord]{}, err
	}
	return do[wire.TrackRecord](ctx, c, call{method: http.MethodGet, path: path, kind: read})
}

// ListFilters is GET /api/v1/filters.
func (c *Client) ListFilters(ctx context.Context, lp wire.ListParams) (Result[[]wire.SavedFilter], error) {
	return do[[]wire.SavedFilter](ctx, c, call{method: http.MethodGet, path: api + "/filters", query: listQuery(lp), kind: read})
}

// CreateFilter is POST /api/v1/filters.
func (c *Client) CreateFilter(ctx context.Context, in wire.FilterCreate) (Result[wire.SavedFilter], error) {
	return withBody[wire.SavedFilter](ctx, c, call{method: http.MethodPost, path: api + "/filters", kind: once}, in)
}

// GetFilter is GET /api/v1/filters/{id}.
func (c *Client) GetFilter(ctx context.Context, id uuid.UUID) (Result[wire.SavedFilter], error) {
	return do[wire.SavedFilter](ctx, c, call{method: http.MethodGet, path: filterPath(id), kind: read})
}

// DeleteFilter is DELETE /api/v1/filters/{id}.
func (c *Client) DeleteFilter(ctx context.Context, id uuid.UUID) error {
	return c.remove(ctx, filterPath(id))
}

// ValidateFilter is POST /api/v1/filters/validate, which changes nothing and
// so is repeatable.
func (c *Client) ValidateFilter(ctx context.Context, where string) (Result[wire.FilterValidation], error) {
	return withBody[wire.FilterValidation](ctx, c,
		call{method: http.MethodPost, path: api + "/filters/validate", kind: repeatable},
		wire.FilterValidateRequest{Where: where})
}

// SendFeedback is POST /api/v1/feedback, answered 204 once the server has
// passed the feedback on. It is not repeated after TIMEOUT: sent twice, it
// arrives twice.
func (c *Client) SendFeedback(ctx context.Context, in wire.FeedbackCreate) error {
	body, err := jsonBody(in)
	if err != nil {
		return err
	}
	_, err = c.send(ctx, call{method: http.MethodPost, path: api + "/feedback", body: body, kind: once, empty: true})
	return err
}

// withBody sends c with in, encoded, as its body.
func withBody[T any](ctx context.Context, cl *Client, c call, in any) (Result[T], error) {
	body, err := jsonBody(in)
	if err != nil {
		return Result[T]{}, err
	}
	c.body = body
	return do[T](ctx, cl, c)
}

// remove sends a DELETE, answered 204. It is not repeated after TIMEOUT.
func (c *Client) remove(ctx context.Context, path string) error {
	_, err := c.send(ctx, call{method: http.MethodDelete, path: path, kind: once, empty: true})
	return err
}

func projectPath(id uuid.UUID) string { return api + "/projects/" + id.String() }
func labelPath(id uuid.UUID) string   { return api + "/labels/" + id.String() }
func filterPath(id uuid.UUID) string  { return api + "/filters/" + id.String() }

// taskPath is /api/v1/tasks/{ref} followed by action.
func taskPath(ref, action string) (string, error) {
	seg, err := refSegment(ref)
	if err != nil {
		return "", err
	}
	return api + "/tasks/" + seg + action, nil
}
