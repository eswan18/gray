package signin_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/signin"
)

// answerRow is one answer of identity's token endpoint, scripted.
type answerRow struct {
	name string
	// write answers; echo is the secret the request carried (the code and
	// the verifier, or the refresh token), for answers that quote it.
	write func(w http.ResponseWriter, echo string)
	// loginOK: the code exchange accepts this answer; refreshOK: so does a
	// refresh.
	loginOK, refreshOK bool
	// signsOut: a refresh answered so ends the sign-in.
	signsOut bool
	// unknown: a refresh answered so may have spent the refresh token.
	unknown bool
	// savesNew: a refresh answered so is not usable as it is, but its new
	// refresh token is, and is stored (the old one is spent), with an
	// access token taken as expired.
	savesNew bool
	want     string // in the error
}

func jsonAnswer(status int, body map[string]any) func(http.ResponseWriter, string) {
	return func(w http.ResponseWriter, _ string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
}

func tokenBody(t testing.TB, change func(map[string]any)) map[string]any {
	b := map[string]any{
		"access_token": "acc-" + randomHex(t, 16), "refresh_token": "ref-" + randomHex(t, 16),
		"token_type": "Bearer", "expires_in": 3600, "scope": "gray:read gray:write",
	}
	if change != nil {
		change(b)
	}
	return b
}

func answerRows(t *testing.T, elsewhere string) []answerRow {
	raw := func(status int, contentType, body string) func(http.ResponseWriter, string) {
		return func(w http.ResponseWriter, _ string) {
			w.Header().Set("Content-Type", contentType)
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}
	}
	return []answerRow{
		{name: "400 invalid_grant", write: jsonAnswer(400, map[string]any{"error": "invalid_grant"}), signsOut: true,
			want: "400 invalid_grant"},
		{name: "400 invalid_request quoting the secret", write: func(w http.ResponseWriter, echo string) {
			jsonAnswer(400, map[string]any{"error": "invalid_request\x1b[31m",
				"error_description": "bad \x1b]0;title\x07 " + echo + " " + strings.Repeat("x", 400)})(w, "")
		}, want: "400 invalid_request"},
		{name: "401 invalid_client", write: jsonAnswer(401, map[string]any{"error": "invalid_client"}), want: "401"},
		{name: "429 in plain text", write: raw(429, "text/plain", "Too Many Requests\n"), want: "too many requests"},
		{name: "500 server_error", write: jsonAnswer(500, map[string]any{"error": "server_error"}), want: "500 server_error"},
		{name: "503 empty", write: raw(503, "text/plain", ""), unknown: true, want: "503"},
		{name: "502 page", write: raw(502, "text/html", "<html><script>alert(1)</script></html>"), unknown: true, want: "502"},
		{name: "200 not JSON", write: raw(200, "text/html", "<html>hello</html>"), unknown: true, want: "not a JSON"},
		{name: "200 with no access token", write: jsonAnswer(200, tokenBody(t, func(b map[string]any) { delete(b, "access_token") })),
			unknown: true, want: "no usable access token"},
		{name: "200 with an access token holding a space", write: jsonAnswer(200, tokenBody(t, func(b map[string]any) {
			b["access_token"] = "acc " + randomHex(t, 8)
		})), unknown: true, want: "no usable access token"},
		{name: "200 with an access token holding a control character", write: jsonAnswer(200, tokenBody(t, func(b map[string]any) {
			b["access_token"] = "acc\x1b" + randomHex(t, 8)
		})), unknown: true, want: "no usable access token"},
		{name: "200 with a refresh token holding a newline", write: jsonAnswer(200, tokenBody(t, func(b map[string]any) {
			b["refresh_token"] = "ref\n" + randomHex(t, 8)
		})), unknown: true, want: "refresh token"},
		{name: "200 of another token type", write: jsonAnswer(200, tokenBody(t, func(b map[string]any) { b["token_type"] = "mac" })),
			savesNew: true, want: "not a Bearer token"},
		{name: "200 with expires_in 0", write: jsonAnswer(200, tokenBody(t, func(b map[string]any) { b["expires_in"] = 0 })),
			savesNew: true, want: "expires_in"},
		{name: "200 with expires_in a string", write: jsonAnswer(200, tokenBody(t, func(b map[string]any) { b["expires_in"] = "3600" })),
			savesNew: true, want: "expires_in"},
		{name: "200 with expires_in of years", write: jsonAnswer(200, tokenBody(t, func(b map[string]any) { b["expires_in"] = 1e9 })),
			savesNew: true, want: "expires_in"},
		{name: "200 of another token type and no refresh token", write: jsonAnswer(200, tokenBody(t, func(b map[string]any) {
			b["token_type"] = "mac"
			delete(b, "refresh_token")
		})), unknown: true, want: "not a Bearer token"},
		{name: "200 with more after the JSON", write: func(w http.ResponseWriter, _ string) {
			data, _ := json.Marshal(tokenBody(t, nil))
			raw(200, "application/json", string(data)+"{}")(w, "")
		}, unknown: true, want: "more after"},
		{name: "200 over 64 KiB", write: jsonAnswer(200, tokenBody(t, func(b map[string]any) { b["pad"] = strings.Repeat("x", 70<<10) })),
			unknown: true, want: "larger than 64 KiB"},
		{name: "200 Bearer in another case", write: jsonAnswer(200, tokenBody(t, func(b map[string]any) { b["token_type"] = "bearer" })),
			loginOK: true, refreshOK: true},
		{name: "200 with no refresh token", write: jsonAnswer(200, tokenBody(t, func(b map[string]any) { delete(b, "refresh_token") })),
			refreshOK: true, want: "no refresh token"},
		{name: "307 elsewhere", write: func(w http.ResponseWriter, _ string) {
			w.Header().Set("Location", elsewhere)
			w.WriteHeader(http.StatusTemporaryRedirect)
		}, want: "does not follow redirects"},
		{name: "308 elsewhere", write: func(w http.ResponseWriter, _ string) {
			w.Header().Set("Location", elsewhere)
			w.WriteHeader(http.StatusPermanentRedirect)
		}, want: "does not follow redirects"},
	}
}

// elsewhereServer counts the requests that reach it: a redirect target
// that must never see one.
func elsewhereServer(t *testing.T) (string, *atomic.Int32) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n.Add(1)
		jsonAnswer(200, tokenBody(t, nil))(w, "")
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/oauth/token", &n
}

// holdsPartOf reports whether s holds 12 characters in a row of secret.
func holdsPartOf(s, secret string) bool {
	for i := 0; i+12 <= len(secret); i++ {
		if strings.Contains(s, secret[i:i+12]) {
			return true
		}
	}
	return false
}

var controlCharacter = regexp.MustCompile(`[\x00-\x1f\x7f]`)

func TestTokenEndpointAnswersAtLogin(t *testing.T) {
	elsewhere, reached := elsewhereServer(t)
	for _, row := range answerRows(t, elsewhere) {
		t.Run(row.name, func(t *testing.T) {
			idp := newIDP(t)
			p := newIdentityProxy(t, idp)
			var secrets []string
			p.setToken(func(w http.ResponseWriter, r *http.Request, _ func() page) {
				secrets = []string{r.PostForm.Get("code"), r.PostForm.Get("code_verifier")}
				row.write(w, strings.Join(secrets, " "))
			})
			b := newBrowser()
			tokens, err := signin.Login(context.Background(), loginOptions(t, idp, b, &listenRecorder{}, io.Discard))
			page := b.last(t)
			if row.loginOK {
				require.NoError(t, err)
				assert.Contains(t, page.body, "Signed in")
				return
			}
			require.Error(t, err)
			assert.Empty(t, tokens.Access.Reveal())
			assert.Contains(t, page.body, "Sign-in failed")
			assert.Contains(t, err.Error(), row.want)
			for _, s := range secrets {
				assert.False(t, holdsPartOf(err.Error(), s), "the error holds part of a secret: %s", err)
			}
			assert.False(t, controlCharacter.MatchString(err.Error()), "%q", err.Error())
			assert.LessOrEqual(t, len(err.Error()), 600)
			assert.NotContains(t, err.Error(), "<script")
			var te *signin.TokenEndpointError
			require.ErrorAs(t, err, &te)
		})
	}
	assert.Equal(t, int32(0), reached.Load(), "a redirect was followed")
}

func TestTokenEndpointAnswersAtRefresh(t *testing.T) {
	elsewhere, reached := elsewhereServer(t)
	for _, row := range answerRows(t, elsewhere) {
		t.Run(row.name, func(t *testing.T) {
			idp := newIDP(t)
			p := newIdentityProxy(t, idp)
			f := newSessionFixture(t, idp, p.URL)
			seed := f.seed(t, 30*time.Second)
			p.setToken(func(w http.ResponseWriter, r *http.Request, _ func() page) {
				row.write(w, r.PostForm.Get("refresh_token"))
			})
			sess := f.session()
			got, err := sess.Token(context.Background())
			stored, ok := f.stored(t)
			switch {
			case row.refreshOK:
				require.NoError(t, err)
				require.True(t, ok)
				sameToken(t, stored.Access.Reveal(), got, "access token")
				return
			case row.signsOut:
				var so *signin.SignedOutError
				require.ErrorAs(t, err, &so)
				assert.False(t, ok, "the tokens were kept")
				return
			case row.savesNew:
				// The old refresh token is spent: the new one is kept, so
				// that the next command can use it, with its access token
				// taken as expired, and the problem is reported.
				var re *signin.RefreshError
				require.ErrorAs(t, err, &re)
				assert.False(t, re.Unknown)
				assert.Contains(t, err.Error(), row.want)
				assert.Contains(t, err.Error(), "kept")
				require.True(t, ok)
				differentToken(t, seed.Refresh.Reveal(), stored.Refresh.Reveal(), "refresh token")
				assert.False(t, stored.ExpiresAt.After(f.clock()), "the new access token is taken as expired: %s", stored.ExpiresAt)
				// This command does not spend the new one too: one refresh.
				_, err = sess.Token(context.Background())
				assert.Error(t, err)
				assert.Equal(t, 1, p.tokenCalls())
				return
			}
			var re *signin.RefreshError
			require.ErrorAs(t, err, &re)
			assert.Equal(t, row.unknown, re.Unknown)
			require.True(t, ok, "the tokens were removed")
			sameTokens(t, seed, stored)
			assert.Contains(t, err.Error(), row.want)
			for _, s := range []string{seed.Access.Reveal(), seed.Refresh.Reveal()} {
				assert.False(t, holdsPartOf(err.Error(), s), "the error holds part of a token: %s", err)
			}
			assert.False(t, controlCharacter.MatchString(err.Error()), "%q", err.Error())
			assert.NotContains(t, err.Error(), "<script")
		})
	}
	assert.Equal(t, int32(0), reached.Load(), "a redirect was followed")
}

// An identity on plain http (loopback only) is never reached through a
// proxy, which would see the refresh token in the clear.
func TestNoProxyOverPlainHTTP(t *testing.T) {
	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { proxied.Add(1) }))
	defer proxy.Close()
	f := newSessionFixture(t, newIDP(t), "")
	f.seed(t, 30*time.Second)
	client := &http.Client{Transport: &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return url.Parse(proxy.URL) }}}
	_, err := f.session(func(o *signin.SessionOptions) { o.HTTP = client }).Token(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "through the proxy")
	assert.Equal(t, int32(0), proxied.Load())
	assert.Equal(t, 0, f.idp.TokenCalls())
}
