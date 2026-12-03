package store_test

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"log/slog"
	"strings"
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
			// %p, %t, %c and the like are verbs Tokens' Format is not asked
			// about at all: fmt prints the value raw unless nothing raw is
			// there to print.
			for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%p", "%t", "%c", "%U", "%e", "%b", "%o", "%T"} {
				out := fmt.Sprintf(verb, tt.v)
				for _, secret := range secretsOf(tok) {
					assert.NotContains(t, out, secret, "%s shows a token", verb)
				}
			}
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

			// encoding/xml, and testify's failure messages, which dump
			// values with spew: it reads unexported fields and follows
			// pointers.
			data, err = xml.Marshal(xmlHolder{V: tt.v})
			require.NoError(t, err)
			for _, secret := range secretsOf(tok) {
				assert.NotContains(t, string(data), secret, "encoding/xml shows a token")
			}
			rec := &failureRecorder{}
			assert.Equal(rec, tt.v, nil)
			assert.Equal(rec, tt.v, store.Tokens{Scope: "other"})
			assert.Exactly(rec, tt.v, 1)
			require.NotEmpty(t, rec.String())
			for _, secret := range secretsOf(tok) {
				assert.NotContains(t, rec.String(), secret, "testify's diff shows a token")
			}
		})
	}
	assert.Equal(t, "[redacted]", tok.String())
	assert.Equal(t, "store.Tokens{[redacted]}", tok.GoString())
	assert.Equal(t, slog.StringValue("[redacted]"), tok.LogValue())
}

// xmlHolder gives encoding/xml an element to marshal a value in.
type xmlHolder struct {
	XMLName xml.Name `xml:"holder"`
	V       any
}

// failureRecorder is an assert.TestingT that keeps the failure messages.
type failureRecorder struct{ msgs []string }

func (r *failureRecorder) Errorf(format string, args ...any) {
	r.msgs = append(r.msgs, fmt.Sprintf(format, args...))
}

func (r *failureRecorder) String() string { return strings.Join(r.msgs, "\n") }

// A Secret shows nothing but through Reveal.
func TestSecret(t *testing.T) {
	v := "acc-" + randomHex(t, 16)
	s := store.NewSecret(v)
	assert.True(t, s.Reveal() == v, "Reveal is not the value")
	assert.False(t, s.IsEmpty())
	assert.True(t, store.NewSecret("").IsEmpty())
	assert.True(t, store.Secret{}.IsEmpty())
	assert.Empty(t, store.Secret{}.Reveal())
	for _, out := range []string{fmt.Sprint(s), fmt.Sprintf("%#v %+v %q %x %p %t", s, s, s, s, s, s), s.String(), s.GoString()} {
		assert.NotContains(t, out, v)
	}
	data, err := json.Marshal(s)
	require.NoError(t, err)
	assert.Equal(t, `"[redacted]"`, string(data))
	data, err = xml.Marshal(xmlHolder{V: s})
	require.NoError(t, err)
	assert.NotContains(t, string(data), v)
	text, err := s.MarshalText()
	require.NoError(t, err)
	assert.Equal(t, "[redacted]", string(text))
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
	require.Len(t, members, 7, "the members are exactly the record's")
	assert.True(t, members["access_token"] == tok.Access.Reveal(), "access_token")
	assert.True(t, members["refresh_token"] == tok.Refresh.Reveal(), "refresh_token")
	assert.Equal(t, "2026-12-01T10:30:00Z", members["expires_at"], "stored in UTC")
	assert.Equal(t, tok.Scope, members["scope"])
	assert.Equal(t, tok.ClientID, members["client_id"])
	assert.Equal(t, tok.TokenURL, members["token_url"])
	assert.Equal(t, f.srv.account, members["server"], "the record names its server")

	got := f.mustLoad(t)
	sameTokens(t, tok, got)

	// A member written by a newer gray is tolerated when read, and dropped
	// when this gray writes the record again: a record is always written
	// whole from what this gray knows, since the member may describe the
	// tokens being replaced.
	members["from_a_newer_gray"] = "x-" + randomHex(t, 4)
	data, err := json.Marshal(members)
	require.NoError(t, err)
	writePrivate(t, f.tokensPath(), data)
	got = f.mustLoad(t)
	assert.True(t, members["access_token"] == got.Access.Reveal())

	next := newTokens(t)
	require.NoError(t, f.store.Save(next))
	assert.NotContains(t, string(readFile(t, f.tokensPath())), "from_a_newer_gray")
}

func TestSaveRefusesTokensWithoutAnAccessToken(t *testing.T) {
	f := newFixture(t, store.NoKeychain{})
	tok := newTokens(t)
	tok.Access = store.Secret{}
	assert.Error(t, f.store.Save(tok))
	_, recorded := f.kind(t)
	assert.False(t, recorded)
	assert.NoFileExists(t, f.tokensPath())
}
