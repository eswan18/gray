package mcp

import (
	"context"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/webwire"
	"github.com/eswan18/gray/api/wire"
)

// Operations are the methods of *ops.Ops the tools call, and nothing else:
// what this package depends on, said in one place. Every exported method
// of *ops.Ops is here or in notInMCP, with its reason
// (TestEveryOperationIsReachable).
type Operations interface {
	Me(ctx context.Context, userID uuid.UUID) (wire.User, error)
	Home(ctx context.Context, userID uuid.UUID) (webwire.Home, error)

	ListTasks(ctx context.Context, userID uuid.UUID, p wire.TaskListParams) ([]wire.Task, error)
	GetTask(ctx context.Context, userID uuid.UUID, ref string) (wire.Task, error)
	ListComments(ctx context.Context, userID uuid.UUID, ref string, lp wire.ListParams) ([]wire.Comment, error)
	ListTaskEvents(ctx context.Context, userID uuid.UUID, ref string, lp wire.ListParams) ([]wire.TaskEvent, error)
	ListProjects(ctx context.Context, userID uuid.UUID, lp wire.ListParams) ([]wire.Project, error)
	ListLabels(ctx context.Context, userID, projectID uuid.UUID, lp wire.ListParams) ([]wire.Label, error)
	ListFilters(ctx context.Context, userID uuid.UUID, lp wire.ListParams) ([]wire.SavedFilter, error)
	ResolveProject(ctx context.Context, userID uuid.UUID, nameOrID string) (wire.Project, error)
	ResolveFilter(ctx context.Context, userID uuid.UUID, nameOrID string) (wire.SavedFilter, error)

	ResolveLabels(ctx context.Context, userID, projectID uuid.UUID, namesOrIDs []string) ([]wire.Label, error)
	CreateTask(ctx context.Context, userID uuid.UUID, in wire.TaskCreate) (wire.Task, error)
	UpdateTask(ctx context.Context, userID uuid.UUID, ref string, patch wire.TaskPatch) (wire.Task, error)
	CompleteTask(ctx context.Context, userID uuid.UUID, ref string, in wire.CompleteRequest, opts ...ops.ActionOption) (wire.Task, error)
	SkipTask(ctx context.Context, userID uuid.UUID, ref string, in wire.CompleteRequest, opts ...ops.ActionOption) (wire.Task, error)
	ReopenTask(ctx context.Context, userID uuid.UUID, ref string) (wire.Task, error)
	MoveTask(ctx context.Context, userID uuid.UUID, ref string, in wire.MoveRequest) (wire.MoveResult, error)
	SetTaskLabels(ctx context.Context, userID uuid.UUID, ref string, labelIDs []uuid.UUID) (wire.Task, error)
	CreateComment(ctx context.Context, userID uuid.UUID, ref string, in wire.CommentCreate) (wire.Comment, error)

	CreateProject(ctx context.Context, userID uuid.UUID, in wire.ProjectCreate) (wire.Project, error)
	UpdateProject(ctx context.Context, userID, projectID uuid.UUID, patch wire.ProjectPatch) (wire.Project, error)
	CreateLabel(ctx context.Context, userID, projectID uuid.UUID, in wire.LabelCreate) (wire.Label, error)
	UpdateLabel(ctx context.Context, userID, labelID uuid.UUID, patch wire.LabelPatch) (wire.Label, error)
	CreateFilter(ctx context.Context, userID uuid.UUID, in wire.FilterCreate) (wire.SavedFilter, error)
	UpdateFilter(ctx context.Context, userID, filterID uuid.UUID, patch wire.FilterPatch) (wire.SavedFilter, error)

	DeleteTask(ctx context.Context, userID uuid.UUID, ref string) (ops.DeletedTask, error)
	DeleteProject(ctx context.Context, userID, projectID uuid.UUID) (ops.DeletedProject, error)
	DeleteLabel(ctx context.Context, userID, labelID uuid.UUID) (ops.DeletedLabel, error)
	DeleteFilter(ctx context.Context, userID, filterID uuid.UUID) (ops.DeletedFilter, error)
}

var _ Operations = (*ops.Ops)(nil)
