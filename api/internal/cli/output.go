package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/render"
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

// jsonPages writes, for --json, a list gray fetched in pages (allPagesRaw):
// one page as the server sent it; several as one array (spliceJSON).
func (a *app) jsonPages(raws [][]byte) error {
	if len(raws) == 1 {
		return render.JSON(a.env.Stdout, raws[0])
	}
	all, err := spliceJSON(raws)
	if err != nil {
		return err
	}
	return render.JSON(a.env.Stdout, all)
}

// spliceJSON is one JSON array of the elements of arrays, each a JSON array
// as the server sent it, in order: each element's bytes exactly as they
// came, with commas between them (the plan's call for gray label list).
func spliceJSON(arrays [][]byte) ([]byte, error) {
	out := []byte{'['}
	n := 0
	for _, raw := range arrays {
		var elems []json.RawMessage
		if err := json.Unmarshal(raw, &elems); err != nil {
			return nil, fmt.Errorf("reading the server's list: %w", err)
		}
		for _, e := range elems {
			if n > 0 {
				out = append(out, ',')
			}
			out = append(out, e...)
			n++
		}
	}
	return append(out, ']'), nil
}
