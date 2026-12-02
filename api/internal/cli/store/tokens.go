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
	"log/slog"
	"time"
)

// Tokens is one sign-in, as identity's token endpoint gave it. The access
// token is never parsed: ExpiresAt comes from the response's expires_in.
//
// The tags name the stored record's members, the same JSON in the keychain
// and in the file. Tokens itself never shows its tokens: it formats as
// "[redacted]" under every fmt verb, in slog and in encoding/json. No other
// type may hold a Tokens in an unexported field, where fmt cannot reach its
// methods and prints the field raw.
type Tokens struct {
	Access    string    `json:"access_token"`
	Refresh   string    `json:"refresh_token"` // "" when identity sent none (Task 4)
	ExpiresAt time.Time `json:"expires_at"`
	Scope     string    `json:"scope"`
	ClientID  string    `json:"client_id"` // the CLI's client at identity, from sign-in
	TokenURL  string    `json:"token_url"` // identity's token endpoint, from sign-in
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
// The store writes the real record through record, which has no methods.
func (t Tokens) MarshalJSON() ([]byte, error) { return json.Marshal(redacted) }

// record is Tokens without its methods: the stored JSON, members as Tokens'
// tags name them.
type record Tokens

// maxRecord is the most a stored record may be. A real one is under 3,000
// bytes; anything far larger is not one, and is not read whole.
const maxRecord = 64 << 10

// ErrCorrupt is the error of a stored sign-in that cannot be read: a record
// that is not a whole JSON object with an access token, or a record of
// which store holds it that names neither. The error never quotes what was
// read.
var ErrCorrupt = errors.New("the stored sign-in cannot be read; run gray login")

// encodeTokens returns the record of t, with ExpiresAt in UTC. Members a
// newer gray added are not kept: a record is always written whole, from
// what this gray knows, since such a member may describe the tokens being
// replaced.
func encodeTokens(t Tokens) ([]byte, error) {
	if t.Access == "" {
		return nil, errors.New("store: no access token to store")
	}
	t.ExpiresAt = t.ExpiresAt.UTC()
	data, err := json.Marshal(record(t))
	if err != nil {
		// A struct of strings and a time cannot fail to encode; this never
		// quotes it anyway.
		return nil, errors.New("store: the sign-in could not be encoded")
	}
	return data, nil
}

// decodeTokens reads a record. Members it does not know, from a newer
// gray, are ignored. Anything else wrong is ErrCorrupt, prefixed with
// where, and never the decoder's message, which can quote what it read.
func decodeTokens(where string, data []byte) (Tokens, error) {
	corrupt := fmt.Errorf("%s: %w", where, ErrCorrupt)
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' || len(data) > maxRecord {
		return Tokens{}, corrupt
	}
	var r record
	if err := json.Unmarshal(data, &r); err != nil {
		return Tokens{}, corrupt
	}
	if r.Access == "" {
		return Tokens{}, corrupt
	}
	return Tokens(r), nil
}
