package cli

import (
	"context"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/wire"
)

// What a command prints: with --json, the server's own bytes for its result
// and nothing else on stdout (render.JSON); for a person, text rendered for
// the account (a.renderOptions), whose today and time zone come from
// GET /me, asked beside the command's own request.

// withMe runs fetch, the command's request, and, for a person, GET /me
// beside it: at most two requests in flight, within the server's cap of
// four per user (client.MaxInFlight holds the rest back). It waits for
// both, and fetch's error comes first. With --json it sends no GET /me and
// returns nil.
func (a *app) withMe(ctx context.Context, c *client.Client, fetch func(context.Context) error) (*wire.User, error) {
	if a.prefs.JSON {
		return nil, fetch(ctx)
	}
	type answer struct {
		me  wire.User
		err error
	}
	done := make(chan answer, 1)
	go func() {
		r, err := c.Me(ctx)
		done <- answer{r.Value, err}
	}()
	err := fetch(ctx)
	me := <-done
	switch {
	case err != nil:
		return nil, err
	case me.err != nil:
		return nil, me.err
	}
	return &me.me, nil
}

// shownError is an error a command has already shown on stderr in a form
// of its own, such as a filter's caret: Run prints nothing more for it,
// and the exit status is still 1.
type shownError struct{ err error }

func (e *shownError) Error() string { return e.err.Error() }
func (e *shownError) Unwrap() error { return e.err }
