package cli

import (
	"context"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/wire"
)

// pickKind is which tasks the picker offers: the default list, or for
// reopen the tasks recently completed (design 5).
type pickKind int

const (
	pickDefault pickKind = iota + 1
	pickReopen
)

// msgNoTask is a command's refusal when it is given no task and cannot
// ask for one.
const msgNoTask = "no task given: pass a reference"

// pickTask is the picker hook of a command given no task reference. Until
// the picker is built (Task 11) it is a usage error, so that nothing waits
// for a person.
func (a *app) pickTask(_ context.Context, _ *client.Client, _ pickKind) (wire.Task, error) {
	return wire.Task{}, &UsageError{Msg: msgNoTask}
}
