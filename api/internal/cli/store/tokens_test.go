package store_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/store"
)

func TestTokensAreNeverFormatted(t *testing.T) {
	tok := newTokens(t)
	type holder struct {
		Tokens store.Tokens
		N      int
	}
	values := []struct {
		name string
		v    any
	}{
		{"Tokens", tok},
		{"*Tokens", &tok},
		{"a struct with an exported Tokens field", holder{Tokens: tok, N: 7}},
		{"a slice of Tokens", []store.Tokens{tok}},
	}
	check := func(t *testing.T, what, out string) {
		t.Helper()
		for _, secret := range secretsOf(tok) {
			assert.NotContains(t, out, secret, "%s shows a token", what)
		}
		assert.Contains(t, out, "[redacted]", what)
	}
	for _, tt := range values {
		t.Run(tt.name, func(t *testing.T) {
			for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
				check(t, verb, fmt.Sprintf(verb, tt.v))
			}
			check(t, "Sprint", fmt.Sprint(tt.v))
			check(t, "Sprintln", fmt.Sprintln(tt.v))
			check(t, "Errorf", fmt.Errorf("%v", tt.v).Error())

			var text, js bytes.Buffer
			slog.New(slog.NewTextHandler(&text, nil)).Info("msg", slog.Any("tokens", tt.v))
			check(t, "slog text", text.String())
			slog.New(slog.NewJSONHandler(&js, nil)).Info("msg", slog.Any("tokens", tt.v))
			check(t, "slog JSON", js.String())

			// encoding/json too, which slog's JSON handler uses for a
			// struct, and which a command printing --json would.
			data, err := json.Marshal(tt.v)
			require.NoError(t, err)
			check(t, "json.Marshal", string(data))
		})
	}
	assert.Equal(t, "[redacted]", tok.String())
	assert.Equal(t, "store.Tokens{[redacted]}", tok.GoString())
	assert.Equal(t, slog.StringValue("[redacted]"), tok.LogValue())
}

func TestExpiresWithin(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		left time.Duration
		want bool
	}{
		{"61 s left", 61 * time.Second, false},
		{"60 s left", 60 * time.Second, true},
		{"59 s left", 59 * time.Second, true},
		{"already expired", -time.Second, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tok := store.Tokens{ExpiresAt: now.Add(tt.left)}
			assert.Equal(t, tt.want, tok.ExpiresWithin(now, 60*time.Second))
		})
	}
	// No expiry at all counts as expired, so it is refreshed.
	assert.True(t, store.Tokens{}.ExpiresWithin(now, 60*time.Second))
}

func TestStoredRecordIsTheTokensAndNothingMore(t *testing.T) {
	f := newFixture(t, store.NoKeychain{})
	tok := newTokens(t)
	tok.ExpiresAt = time.Date(2026, 12, 1, 4, 30, 0, 0, time.FixedZone("CST", -6*3600))
	require.NoError(t, f.store.Save(tok))

	var members map[string]any
	data := readFile(t, f.tokensPath())
	require.NoError(t, json.Unmarshal(data, &members))
	assert.Equal(t, map[string]any{
		"access_token":  tok.Access,
		"refresh_token": tok.Refresh,
		"expires_at":    "2026-12-01T10:30:00Z", // stored in UTC
		"scope":         tok.Scope,
		"client_id":     tok.ClientID,
		"token_url":     tok.TokenURL,
	}, members)

	got := f.mustLoad(t)
	assert.True(t, got.ExpiresAt.Equal(tok.ExpiresAt))
	got.ExpiresAt, tok.ExpiresAt = time.Time{}, time.Time{}
	assert.Equal(t, tok, got)

	// A member written by a newer gray is tolerated when read, and dropped
	// when this gray writes the record again: a record is always written
	// whole from what this gray knows, since the member may describe the
	// tokens being replaced.
	members["from_a_newer_gray"] = "x-" + randomHex(t, 4)
	data, err := json.Marshal(members)
	require.NoError(t, err)
	writePrivate(t, f.tokensPath(), data)
	got = f.mustLoad(t)
	assert.Equal(t, members["access_token"], got.Access)

	next := newTokens(t)
	require.NoError(t, f.store.Save(next))
	assert.NotContains(t, string(readFile(t, f.tokensPath())), "from_a_newer_gray")
}

func TestSaveRefusesTokensWithoutAnAccessToken(t *testing.T) {
	f := newFixture(t, store.NoKeychain{})
	tok := newTokens(t)
	tok.Access = ""
	assert.Error(t, f.store.Save(tok))
	_, recorded := f.kind(t)
	assert.False(t, recorded)
	assert.NoFileExists(t, f.tokensPath())
}
