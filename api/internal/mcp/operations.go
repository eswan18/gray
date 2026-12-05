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
}

var _ Operations = (*ops.Ops)(nil)
