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

// msgNoTerminal is that refusal when there is no terminal for the picker.
const msgNoTerminal = msgNoTask + " (the picker needs a terminal)"

// needTask refuses, before any request, a command given no task reference
// when there is no terminal for the picker to ask on: a usage error (design
// 5), whether this machine is signed in or not (Task 9 review).
func (a *app) needTask(refs []string) error {
	if len(refs) == 0 && !a.canAsk() {
		return &UsageError{Msg: msgNoTerminal}
	}
	return nil
}

// pickTask is the picker hook of a command given no task reference. Until
// the picker is built (Task 11) it is a usage error, so that nothing waits
// for a person.
func (a *app) pickTask(_ context.Context, _ *client.Client, _ pickKind) (wire.Task, error) {
	return wire.Task{}, &UsageError{Msg: msgNoTask}
}
