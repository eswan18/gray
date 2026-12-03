package cli

import (
	"context"
	"strings"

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
// returns nil. When fetch succeeded and only GET /me failed, what fetch got
// is still shown: it returns nil, having said on stderr that dates are
// shown in full, since the account's today is not known (rough edge).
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
		a.notice("notice: your account's today could not be read (" + strings.TrimSuffix(a.explainSignIn(me.err).Error(), ".") +
			"); dates are shown in full")
		return nil, nil
	}
	return &me.me, nil
}

// shownError is an error a command has already shown on stderr in a form
// of its own, such as a filter's caret: Run prints nothing more for it,
// and the exit status is still 1.
type shownError struct{ err error }

func (e *shownError) Error() string { return e.err.Error() }
func (e *shownError) Unwrap() error { return e.err }
