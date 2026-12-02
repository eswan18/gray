// Package store keeps a server's tokens on this machine: in the operating
// system's keychain where there is one, and otherwise in a file only the
// user can read (design 8.2). Which of the two holds a server's tokens is
// recorded when they are first saved, and followed from then on.
//
// Nothing here ever shows a token: Tokens redacts itself, and no error or
// notice quotes one.
package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/eswan18/gray/api/internal/cli/prefs"
)

// Tokens is one sign-in, as identity's token endpoint gave it. The access
// token is never parsed: ExpiresAt comes from the response's expires_in.
//
// Tokens never shows its tokens. They are Secrets, which hold their value
// in a function: fmt (under every verb, those Format is never asked about
// included), slog, encoding/json, encoding/xml and reflection-based
// printers such as testify's diffs reach a function's address, never what
// it holds. Only Reveal gives the value, and the store's own record type
// writes it. Tokens values cannot be compared with == or testify's Equal;
// compare their members.
type Tokens struct {
	Access    Secret
	Refresh   Secret // empty when identity sent none (Task 4)
	ExpiresAt time.Time
	Scope     string
	ClientID  string // the CLI's client at identity, from sign-in
	TokenURL  string // identity's token endpoint, from sign-in
}

const redacted = "[redacted]"

// ExpiresWithin reports whether the access token expires within d of now,
// or already has. Tokens with no expiry count as expiring.
func (t Tokens) ExpiresWithin(now time.Time, d time.Duration) bool {
	return !now.Add(d).Before(t.ExpiresAt)
}

// String is "[redacted]".
func (t Tokens) String() string { return redacted }

// GoString is "store.Tokens{[redacted]}".
func (t Tokens) GoString() string { return "store.Tokens{" + redacted + "}" }

// Format writes "[redacted]" for every verb.
func (t Tokens) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(redacted)) }

// LogValue is "[redacted]".
func (t Tokens) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalJSON is the JSON string "[redacted]", so that a Tokens inside a
// struct given to slog's JSON handler or to a --json printer shows nothing.
func (t Tokens) MarshalJSON() ([]byte, error) { return json.Marshal(redacted) }

// Secret is a token. Its value is held by a function, which nothing that
// prints or encodes a value looks inside; Reveal returns it. The zero
// Secret is empty.
type Secret struct {
	value func() string
}

// NewSecret holds s.
func NewSecret(s string) Secret {
	if s == "" {
		return Secret{}
	}
	return Secret{value: func() string { return s }}
}

// Reveal returns the secret's value, for the one place that must send or
// store it.
func (s Secret) Reveal() string {
	if s.value == nil {
		return ""
	}
	return s.value()
}

// IsEmpty reports whether the secret has no value.
func (s Secret) IsEmpty() bool { return s.Reveal() == "" }

func (s Secret) String() string               { return redacted }
func (s Secret) GoString() string             { return "store.Secret{" + redacted + "}" }
func (s Secret) Format(f fmt.State, _ rune)   { _, _ = f.Write([]byte(redacted)) }
func (s Secret) LogValue() slog.Value         { return slog.StringValue(redacted) }
func (s Secret) MarshalJSON() ([]byte, error) { return json.Marshal(redacted) }
func (s Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// record is the stored JSON: the store's own encoding, member by member.
// It carries the server it belongs to, which Load compares with the
// directory's.
type record struct {
	Access    string    `json:"access_token"`
	Refresh   string    `json:"refresh_token"`
	ExpiresAt time.Time `json:"expires_at"`
	Scope     string    `json:"scope"`
	ClientID  string    `json:"client_id"`
	TokenURL  string    `json:"token_url"`
	Server    string    `json:"server"`
}

// maxRecord is the most a stored record may be. A real one is under 3,000
// bytes; anything far larger is not one, and is not read whole.
const maxRecord = 64 << 10

// ErrCorrupt is the error of a stored sign-in that cannot be used: a record
// that is not one whole JSON object of the expected members, or whose
// members fail checkTokens, or that names another server; or a record of
// which store holds it that names neither. The error never quotes what was
// read.
var ErrCorrupt = errors.New("the stored sign-in cannot be read; run gray login")

// encodeTokens returns the record of t for server, with ExpiresAt in UTC.
// What checkTokens refuses is not written. Members a newer gray added are
// not kept: a record is always written whole, from what this gray knows,
// since such a member may describe the tokens being replaced.
func encodeTokens(t Tokens, server string) ([]byte, error) {
	if t.Access.IsEmpty() {
		return nil, errors.New("store: no access token to store")
	}
	if problem := checkTokens(t); problem != "" {
		return nil, errors.New("store: the sign-in is not one gray can store: " + problem)
	}
	data, err := json.Marshal(record{
		Access: t.Access.Reveal(), Refresh: t.Refresh.Reveal(), ExpiresAt: t.ExpiresAt.UTC(),
		Scope: t.Scope, ClientID: t.ClientID, TokenURL: t.TokenURL, Server: server,
	})
	if err != nil {
		// A struct of strings and a time cannot fail to encode; this never
		// quotes it anyway.
		return nil, errors.New("store: the sign-in could not be encoded")
	}
	return data, nil
}

// decodeTokens reads a record for server. Anything wrong is ErrCorrupt,
// prefixed with where and with what is wrong, and never the decoder's
// message nor what was read.
func decodeTokens(where string, data []byte, server string) (Tokens, error) {
	corrupt := func(why string) (Tokens, error) {
		return Tokens{}, fmt.Errorf("%s: %s: %w", where, why, ErrCorrupt)
	}
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' || len(data) > maxRecord {
		return corrupt("it is not a record")
	}
	r, why := decodeRecord(data)
	if why != "" {
		return corrupt(why)
	}
	if r.Server != server {
		return corrupt("it names another server than " + server)
	}
	t := Tokens{Access: NewSecret(r.Access), Refresh: NewSecret(r.Refresh), ExpiresAt: r.ExpiresAt,
		Scope: r.Scope, ClientID: r.ClientID, TokenURL: r.TokenURL}
	if t.Access.IsEmpty() {
		return corrupt("it has no access token")
	}
	if problem := checkTokens(t); problem != "" {
		return corrupt(problem)
	}
	return t, nil
}

// recordMembers are the record's members; every one must be there, as a
// JSON string.
var recordMembers = []string{"access_token", "refresh_token", "expires_at", "scope", "client_id", "token_url", "server"}

// decodeRecord reads one JSON object strictly: each member once, the
// record's own spelled exactly (one in another case is refused, not
// matched), each a string, and every one present. A member it does not
// know, from a newer gray, is skipped. It says what is wrong, never quoting
// it.
func decodeRecord(data []byte) (record, string) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return record{}, "it is not a JSON object"
	}
	var r record
	values := map[string]string{}
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return record{}, "it is not a JSON object"
		}
		if seen[key] {
			return record{}, "a member appears twice"
		}
		seen[key] = true
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return record{}, "it is not valid JSON"
		}
		if !slices.Contains(recordMembers, key) {
			if slices.ContainsFunc(recordMembers, func(m string) bool { return strings.EqualFold(m, key) }) {
				return record{}, "a member is spelled in another case"
			}
			continue // a newer gray's
		}
		var v string
		if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &v) != nil {
			return record{}, key + " is not a string"
		}
		values[key] = v
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return record{}, "it is not a JSON object"
	}
	if _, err := dec.Token(); err != io.EOF {
		return record{}, "there is more after the record"
	}
	for _, m := range recordMembers {
		if _, ok := values[m]; !ok {
			return record{}, "it has no " + m
		}
	}
	at, err := time.Parse(time.RFC3339Nano, values["expires_at"])
	if err != nil {
		return record{}, "expires_at is not a time"
	}
	r = record{Access: values["access_token"], Refresh: values["refresh_token"], ExpiresAt: at,
		Scope: values["scope"], ClientID: values["client_id"], TokenURL: values["token_url"], Server: values["server"]}
	return r, ""
}

// checkTokens says what is wrong with t as a record, or "": tokens and the
// client id free of white space and control characters, the client id not
// empty, the scope free of control characters, an expiry, and a token
// endpoint that is https, or http on a loopback address, with no user
// name, password, query or fragment.
func checkTokens(t Tokens) string {
	switch {
	case !plainToken(t.Access.Reveal()):
		return "the access token is not a token"
	case !t.Refresh.IsEmpty() && !plainToken(t.Refresh.Reveal()):
		return "the refresh token is not a token"
	case !plainToken(t.ClientID):
		return "the client id is not one"
	case strings.ContainsFunc(t.Scope, func(r rune) bool { return unicode.IsControl(r) || r == utf8.RuneError }):
		return "the scope holds a control character"
	case t.ExpiresAt.Before(time.Unix(0, 0)):
		return "it has no expiry"
	}
	if strings.ContainsFunc(t.TokenURL, func(r rune) bool { return r <= ' ' || unicode.IsControl(r) || r == utf8.RuneError }) {
		return "the token endpoint is not an address"
	}
	u, err := url.Parse(t.TokenURL)
	switch {
	case err != nil || u.Host == "" || u.Opaque != "":
		return "the token endpoint is not an address"
	case u.User != nil, u.RawQuery != "", u.ForceQuery, u.Fragment != "", strings.Contains(t.TokenURL, "#"):
		return "the token endpoint has a user name, query or fragment"
	case u.Scheme == "https":
	case u.Scheme == "http" && prefs.IsLoopback(u):
	default:
		return "the token endpoint is not https, nor http on a loopback address"
	}
	return ""
}

// plainToken reports whether s is non-empty and holds no white space,
// control character or invalid UTF-8.
func plainToken(s string) bool {
	return s != "" && utf8.ValidString(s) &&
		!strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}
