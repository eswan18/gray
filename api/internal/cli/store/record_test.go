package store_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/store"
)

// A stored record is checked before anything of it is used (defence in
// depth: a refresh token is sent only to the endpoint this run's /config
// names, whatever the record says). Each of these is ErrCorrupt.
func TestRecordIsValidated(t *testing.T) {
	type rec = map[string]any
	good := func(f *fixture) rec {
		tok := newTokens(t)
		return rec{"access_token": tok.Access.Reveal(), "refresh_token": tok.Refresh.Reveal(),
			"expires_at": "2026-12-01T10:30:00Z", "scope": "gray:read gray:write", "client_id": "gray-cli",
			"token_url": "https://id.test/oauth/token", "server": f.srv.account}
	}
	encode := func(t *testing.T, r rec) string {
		data, err := json.Marshal(r)
		require.NoError(t, err)
		return string(data)
	}
	with := func(member string, value any) func(*testing.T, *fixture) string {
		return func(t *testing.T, f *fixture) string {
			r := good(f)
			if value == nil {
				delete(r, member)
			} else {
				r[member] = value
			}
			return encode(t, r)
		}
	}
	raw := func(change func(goodJSON string) string) func(*testing.T, *fixture) string {
		return func(t *testing.T, f *fixture) string { return change(encode(t, good(f))) }
	}
	refused := []struct {
		name   string
		record func(*testing.T, *fixture) string
	}{
		{"a token endpoint on plain http elsewhere", with("token_url", "http://attacker.test/oauth/token")},
		{"a token endpoint of another scheme", with("token_url", "ftp://id.test/oauth/token")},
		{"a token endpoint with user info", with("token_url", "https://u:p@id.test/oauth/token")},
		{"a token endpoint with a query", with("token_url", "https://id.test/oauth/token?x=1")},
		{"a token endpoint with a fragment", with("token_url", "https://id.test/oauth/token#x")},
		{"a token endpoint with a control character", with("token_url", "https://id.test/oauth/token\x1b[31m")},
		{"a token endpoint with a space", with("token_url", "https://id.test/oauth/ token")},
		{"a token endpoint that is not a URL", with("token_url", "id.test")},
		{"no token endpoint", with("token_url", nil)},
		{"no server", with("server", nil)},
		{"another server", with("server", "https://evil.test")},
		{"no client id", with("client_id", "")},
		{"a client id with a space", with("client_id", "gray cli")},
		{"a client id with a control character", with("client_id", "gray\x07")},
		{"an access token with a newline", with("access_token", "acc\nx")},
		{"an access token with a space", with("access_token", "acc x")},
		{"a refresh token with a tab", with("refresh_token", "ref\tx")},
		{"a scope with a control character", with("scope", "gray:read\x00")},
		{"no expiry", with("expires_at", nil)},
		{"an expiry that is a number", with("expires_at", 1796234490)},
		{"an expiry that is not a time", with("expires_at", "tomorrow")},
		{"an access token that is a number", with("access_token", 7)},
		{"an access token that is null", raw(func(g string) string {
			return strings.Replace(g, `"access_token":"`, `"access_token":null,"x":"`, 1)
		})},
		{"a refresh token that is a list", with("refresh_token", []string{"ref"})},
		{"a member in another case", raw(func(g string) string {
			return strings.Replace(g, `"client_id"`, `"Client_ID"`, 1)
		})},
		{"a member in another case beside the real one", raw(func(g string) string {
			return strings.Replace(g, `{`, `{"Token_URL":"https://attacker.test/oauth/token",`, 1)
		})},
		{"a member twice", raw(func(g string) string {
			return strings.Replace(g, `{`, `{"token_url":"https://attacker.test/oauth/token",`, 1)
		})},
		{"an unknown member twice", raw(func(g string) string {
			return strings.Replace(g, `{`, `{"newer":1,"newer":2,`, 1)
		})},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, store.NoKeychain{})
			require.NoError(t, f.store.Save(newTokens(t)))
			writePrivate(t, f.tokensPath(), []byte(tt.record(t, f)))
			_, ok, err := f.store.Load()
			require.Error(t, err)
			assert.ErrorIs(t, err, store.ErrCorrupt)
			assert.Contains(t, err.Error(), "gray login")
			assert.False(t, ok)
			assert.NotContains(t, err.Error(), "attacker")
			assert.NotContains(t, err.Error(), "\x1b")
		})
	}

	accepted := []struct {
		name   string
		record func(*testing.T, *fixture) string
	}{
		{"a member from a newer gray", with("newer", map[string]any{"x": 1})},
		{"a loopback token endpoint on plain http", with("token_url", "http://127.0.0.1:9/oauth/token")},
		{"localhost on plain http", with("token_url", "http://localhost:9/oauth/token")},
		{"no refresh token", with("refresh_token", "")},
		{"an empty scope", with("scope", "")},
	}
	for _, tt := range accepted {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, store.NoKeychain{})
			require.NoError(t, f.store.Save(newTokens(t)))
			writePrivate(t, f.tokensPath(), []byte(tt.record(t, f)))
			_, ok, err := f.store.Load()
			require.NoError(t, err)
			assert.True(t, ok)
		})
	}
}

// What would not pass Load is not saved either.
func TestSaveRefusesARecordLoadWouldRefuse(t *testing.T) {
	for name, change := range map[string]func(*store.Tokens){
		"an endpoint elsewhere on plain http": func(tok *store.Tokens) { tok.TokenURL = "http://attacker.test/oauth/token" },
		"a client id with a space":            func(tok *store.Tokens) { tok.ClientID = "gray cli" },
		"an access token with a newline":      func(tok *store.Tokens) { tok.Access = store.NewSecret("acc\nx") },
		"no expiry":                           func(tok *store.Tokens) { tok.ExpiresAt = tok.ExpiresAt.AddDate(-3000, 0, 0) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, store.NoKeychain{})
			tok := newTokens(t)
			change(&tok)
			require.Error(t, f.store.Save(tok))
			assert.NoFileExists(t, f.tokensPath())
		})
	}
}
