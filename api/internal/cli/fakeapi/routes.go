package fakeapi

import (
	"github.com/eswan18/gray/api/wire"
)

// Route is one route of the API that the command-line client calls, and what
// the fake holds a request to it to, as the server does.
type Route struct {
	// Method and Pattern are the route's net/http pattern, as the server's
	// route table (api.Routes) writes it.
	Method, Pattern string
	// Body is a zero value of the wire type the body decodes into, strictly
	// (httpx.DecodeJSON), or nil for a route that takes no body: none, or
	// {} for a route that is not a GET, as the server's noBody allows.
	Body any
	// BodyOptional is set when the body may be left out entirely
	// (httpx.DecodeJSONOrEmpty): complete and skip.
	BodyOptional bool
	// Query lists the query parameters the route takes; any other, or one
	// given twice, is refused.
	Query []string
	// Public is set for the one route that needs no sign-in and must be
	// sent no token: GET /api/v1/config.
	Public bool
	// Sorts are a list's sort keys, sorted, as the server's store lists
	// them; nil for a route that is not a list.
	Sorts []string
	// SortWithPage: the server reports an unknown sort key together with
	// paging problems (ops' listPage: tasks and filters); otherwise paging
	// is checked first, and the sort key only once paging is fine.
	SortWithPage bool

	// check is a rule of the route's own beyond the body's shape, returning
	// a field and its problem, or "" when the body is fine.
	check func(body any) (field, problem string)
}

// The parameters of a list, and of the task list.
var (
	listParams     = []string{"limit", "offset", "sort", "order"}
	taskListParams = []string{"where", "filter_id", "project_id", "limit", "offset", "sort", "order"}
)

// The sort keys of each list (internal/store: projects.go, labels.go,
// comments.go, events.go and filters.go's sorts, and tasks.go's
// taskSortKeys).
var (
	nameSorts    = []string{"created_at", "name", "updated_at"}
	commentSorts = []string{"created_at", "updated_at"}
	eventSorts   = []string{"occurred_at"}
	filterSorts  = []string{"created_at", "name", "position", "updated_at"}
	taskSorts    = []string{"completed_at", "created_at", "due_date", "priority", "title", "updated_at"}
)

// routes is every route the client calls, and nothing else (server design
// 7.2). Task 5's drift test checks it against the server's route table.
var routes = []Route{
	{Method: "GET", Pattern: "/api/v1/config", Public: true},

	{Method: "GET", Pattern: "/api/v1/me"},
	{Method: "PATCH", Pattern: "/api/v1/me", Body: wire.UserPatch{}},

	{Method: "GET", Pattern: "/api/v1/projects", Query: listParams, Sorts: nameSorts},
	{Method: "POST", Pattern: "/api/v1/projects", Body: wire.ProjectCreate{}},
	{Method: "PATCH", Pattern: "/api/v1/projects/{id}", Body: wire.ProjectPatch{}},
	{Method: "DELETE", Pattern: "/api/v1/projects/{id}"},

	{Method: "GET", Pattern: "/api/v1/projects/{id}/labels", Query: listParams, Sorts: nameSorts},
	{Method: "POST", Pattern: "/api/v1/projects/{id}/labels", Body: wire.LabelCreate{}},
	{Method: "PATCH", Pattern: "/api/v1/labels/{id}", Body: wire.LabelPatch{}},
	{Method: "DELETE", Pattern: "/api/v1/labels/{id}"},

	{Method: "GET", Pattern: "/api/v1/tasks", Query: taskListParams, Sorts: taskSorts, SortWithPage: true},
	{Method: "POST", Pattern: "/api/v1/tasks", Body: wire.TaskCreate{}},
	{Method: "GET", Pattern: "/api/v1/tasks/{ref}"},
	{Method: "PATCH", Pattern: "/api/v1/tasks/{ref}", Body: wire.TaskPatch{}},
	{Method: "DELETE", Pattern: "/api/v1/tasks/{ref}"},
	{Method: "POST", Pattern: "/api/v1/tasks/{ref}/complete", Body: wire.CompleteRequest{}, BodyOptional: true},
	{Method: "POST", Pattern: "/api/v1/tasks/{ref}/skip", Body: wire.CompleteRequest{}, BodyOptional: true},
	{Method: "POST", Pattern: "/api/v1/tasks/{ref}/reopen"},
	{Method: "POST", Pattern: "/api/v1/tasks/{ref}/move", Body: wire.MoveRequest{}},
	{Method: "PUT", Pattern: "/api/v1/tasks/{ref}/labels", Body: wire.TaskLabelsRequest{}, check: labelIDsPresent},

	{Method: "GET", Pattern: "/api/v1/tasks/{ref}/comments", Query: listParams, Sorts: commentSorts},
	{Method: "GET", Pattern: "/api/v1/tasks/{ref}/events", Query: listParams, Sorts: eventSorts, SortWithPage: true},
	{Method: "GET", Pattern: "/api/v1/tasks/{ref}/record"},
	{Method: "POST", Pattern: "/api/v1/tasks/{ref}/comments", Body: wire.CommentCreate{}},

	{Method: "POST", Pattern: "/api/v1/feedback", Body: wire.FeedbackCreate{}},

	{Method: "GET", Pattern: "/api/v1/filters", Query: listParams, Sorts: filterSorts, SortWithPage: true},
	{Method: "POST", Pattern: "/api/v1/filters", Body: wire.FilterCreate{}},
	{Method: "POST", Pattern: "/api/v1/filters/validate", Body: wire.FilterValidateRequest{}},
	{Method: "GET", Pattern: "/api/v1/filters/{id}"},
	{Method: "DELETE", Pattern: "/api/v1/filters/{id}"},
}

// Routes returns the fake's route table: every route the client calls.
func Routes() []Route {
	out := make([]Route, len(routes))
	for i, r := range routes {
		r.Query = append([]string(nil), r.Query...)
		r.Sorts = append([]string(nil), r.Sorts...)
		out[i] = r
	}
	return out
}

// labelIDsPresent is PUT /tasks/{ref}/labels's own rule: label_ids must be
// present and not null, so that a request that forgot it cannot remove
// every label.
func labelIDsPresent(body any) (string, string) {
	if req, ok := body.(*wire.TaskLabelsRequest); ok && req.LabelIDs == nil {
		return "label_ids", "label_ids is required; use [] to remove every label"
	}
	return "", ""
}
