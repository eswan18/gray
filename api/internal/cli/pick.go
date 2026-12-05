package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/picker"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/wire"
)

// pickKind is which tasks the picker offers, and its question: the default
// list, or for reopen the tasks recently completed (design 5).
type pickKind struct {
	prompt string
	reopen bool
}

// The picker of each command that acts on one task.
var (
	pickShow     = pickKind{prompt: "Show which task?"}
	pickEdit     = pickKind{prompt: "Edit which task?"}
	pickDone     = pickKind{prompt: "Complete which task?"}
	pickSkip     = pickKind{prompt: "Skip which task?"}
	pickReopen   = pickKind{prompt: "Reopen which task?", reopen: true}
	pickMove     = pickKind{prompt: "Move which task?"}
	pickRm       = pickKind{prompt: "Delete which task?"}
	pickComment  = pickKind{prompt: "Comment on which task?"}
	pickComments = pickKind{prompt: "Show the comments of which task?"}
)

// The reopen picker's list (the plan's call; its Open question 1): no
// route lists the tasks completed lately, and completing a repeating task
// does not set completed_at, so it offers the tasks completed for good and
// the repeating ones, the most recently changed first, which also takes in
// repeating tasks edited lately.
const (
	reopenWhere = "completed_at IS NOT NULL OR is_recurring"
	reopenSort  = "updated_at"
	reopenLimit = 20
)

// pickerHelp is the paragraph a command's help gives the picker.
func pickerHelp(kind pickKind) string {
	if kind.reopen {
		return `

Given no reference on a terminal, gray lists the tasks completed for good
and the repeating ones, the most recently changed first, for you to pick
one: the arrow keys (or j and k) move, Enter chooses, Escape (or q)
cancels, and typing narrows the list to the tasks whose title holds what
you type or whose short id starts with it (/ first lets the text begin
with j, k or q). Without a terminal, give a reference.`
	}
	return `

Given no reference on a terminal, gray lists your tasks, as gray ls does,
for you to pick one: the arrow keys (or j and k) move, Enter chooses,
Escape (or q) cancels, and typing narrows the list to the tasks whose
title holds what you type or whose short id starts with it (/ first lets
the text begin with j, k or q). Without a terminal, give a reference.`
}

// maxPickerHeight is the most tasks the picker shows at once.
const maxPickerHeight = 10

// The picker's footer when its list fills a page, which may leave tasks
// out (CLI design, section 5, "The picker"): typing narrows only what was
// listed. Each fits in 80 columns.
const (
	msgFirstPage       = "Only the first 200 tasks; pass a reference (gray ls --where or --project)"
	msgFirstReopenPage = "Only the 20 most recently changed; pass a reference (gray ls --where)"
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

// pickTask is the task a person picks, for a command given no reference:
// the list kind offers, fetched once (and GET /me beside it, for today),
// shown on stderr by the picker, one row per task as gray ls shows it. It
// runs only on a terminal: every command that calls it has called needTask
// first, which refuses before any request when there is none (one check,
// in one place).
func (a *app) pickTask(ctx context.Context, c *client.Client, kind pickKind) (wire.Task, error) {
	p, page := wire.TaskListParams{}, defaultListLimit
	footer := msgFirstPage
	if kind.reopen {
		page, footer = reopenLimit, msgFirstReopenPage
		where := reopenWhere
		p = wire.TaskListParams{Where: &where, ListParams: wire.ListParams{Sort: reopenSort, Order: "desc", Limit: reopenLimit}}
	}
	var r client.Result[[]wire.Task]
	me, err := a.withMe(ctx, c, func(ctx context.Context) error {
		var err error
		r, err = c.ListTasks(ctx, p)
		return err
	})
	if err != nil {
		return wire.Task{}, err
	}
	tasks := r.Value
	if len(tasks) < page {
		footer = ""
	}
	if len(tasks) == 0 {
		if kind.reopen {
			a.notice("No completed or repeating tasks to pick from.")
		} else {
			a.notice("No tasks to pick from.")
		}
		return wire.Task{}, &shownError{err: picker.ErrNoItems}
	}
	width := a.env.ErrWidth
	if width <= 0 {
		width = 80
	}
	items, err := pickerItems(tasks, a.renderOptions(me), width)
	if err != nil {
		return wire.Task{}, err
	}
	height := maxPickerHeight
	if a.env.ErrHeight > 0 {
		// The prompt, the status line, the footer if any, and one line to
		// spare.
		spare := 3
		if footer != "" {
			spare++
		}
		height = min(height, max(a.env.ErrHeight-spare, 1))
	}
	i, err := picker.Pick(ctx, items, picker.Options{Out: a.env.Stderr, Height: height, Width: width,
		Prompt: kind.prompt, MakeRaw: a.env.MakeRaw, Discard: a.env.DiscardInput, After: a.env.After, Footer: footer})
	switch {
	case errors.Is(err, picker.ErrCancelled):
		a.notice("Nothing picked.")
		return wire.Task{}, &shownError{err: err}
	case err != nil:
		return wire.Task{}, err
	}
	return tasks[i], nil
}

// pickerItems are tasks as the picker's rows: each row is the task's line
// of gray ls, rendered (render.Tasks, without colour) for a terminal of
// width columns less the one the picker leaves free, its indent dropped for
// the picker's own mark. render cleans every byte of a task's text and
// writes exactly one line per task; a list that came out otherwise is an
// error rather than rows out of step with their tasks.
func pickerItems(tasks []wire.Task, o render.Options, width int) ([]picker.Item, error) {
	o.Color, o.Width = false, max(width-1, 1)
	var b strings.Builder
	if err := render.Tasks(&b, tasks, o); err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	if len(lines) != len(tasks) {
		return nil, fmt.Errorf("the picker's list has %d lines for %d tasks", len(lines), len(tasks))
	}
	items := make([]picker.Item, len(tasks))
	for i, t := range tasks {
		items[i] = picker.Item{Key: t.ShortID, Line: strings.TrimPrefix(lines[i], "  "), Search: t.Title}
	}
	return items, nil
}
