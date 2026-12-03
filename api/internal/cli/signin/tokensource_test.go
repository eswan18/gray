package signin_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/signin"
)

var _ client.TokenSource = (*signin.Session)(nil)

// The Session as the API client's token source: the stored token is sent;
// a 401 renews it once, and the retry carries the new one.
func TestSessionIsTheClientsTokenSource(t *testing.T) {
	f := newSessionFixture(t, newIDP(t), "")
	seed := f.seed(t, 50*time.Minute)
	api := fakeapi.New(t)
	api.Reply(http.MethodGet, "/api/v1/me",
		fakeapi.Err(http.StatusUnauthorized, "UNAUTHORIZED", "Token not accepted", nil),
		fakeapi.OK(fakeapi.Me()))
	c := client.New(client.Options{Server: mustServer(t, api.URL), Tokens: f.session(), HTTP: fakeapi.LoopbackOnly()})
	_, err := c.Me(context.Background())
	require.NoError(t, err)

	reqs := api.Requests()
	require.Len(t, reqs, 2)
	sameToken(t, "Bearer "+seed.Access.Reveal(), reqs[0].Header.Get("Authorization"), "first request's token")
	stored, _ := f.stored(t)
	differentToken(t, seed.Access.Reveal(), stored.Access.Reveal(), "access token")
	sameToken(t, "Bearer "+stored.Access.Reveal(), reqs[1].Header.Get("Authorization"), "retry's token")
	assert.Equal(t, 1, f.idp.RefreshCalls())
}
