package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	jwksPath = "/.well-known/jwks.json"
	// jwksMaxAge is how long fetched keys are used. After it the keys are
	// fetched again before any token is checked, and if that fails the
	// answer is "unreachable": stale keys are never used.
	jwksMaxAge = 10 * time.Minute
	// jwksCooldown is how soon after one fetch a token with an unknown kid
	// may cause another. Without it a stream of made-up kids would be a
	// stream of fetches.
	jwksCooldown = 30 * time.Second
	// jwksTimeout bounds one fetch.
	jwksTimeout = 5 * time.Second
	// jwksFailureMemory is how long a failed fetch is the answer: within
	// it, a token that needs a fetch is told "unreachable" at once, so an
	// outage at identity is not met with a fetch for every request.
	jwksFailureMemory = 5 * time.Second

	// Key fetches share identity's per-IP allowance with the token
	// endpoint (see budget.go). They need no budget of their own: the
	// cache, the cooldown and the failure memory above hold them to about
	// one every five seconds at most.

	// jwksMaxBytes bounds the key set's size. Identity's is a few hundred
	// bytes; a larger one is refused, not cut short.
	jwksMaxBytes = 64 << 10
	// jwksMaxKeys bounds how many keys a set may list.
	jwksMaxKeys = 32
)

// errKeysUnreachable means identity's keys could not be obtained, so no
// verdict on the token was reached. A bearer client is told 503 and to
// retry, never 401, which would send it to sign in again for nothing.
var errKeysUnreachable = errors.New("auth: identity's keys are unreachable")

// keysError is errKeysUnreachable with the reason, for the log.
type keysError struct{ reason string }

func (e *keysError) Error() string { return errKeysUnreachable.Error() + ": " + e.reason }
func (e *keysError) Unwrap() error { return errKeysUnreachable }

func unreachable(format string, args ...any) error {
	return &keysError{reason: fmt.Sprintf(format, args...)}
}

// endpoint is identity's address for path: base with one trailing slash
// dropped, then path.
func endpoint(base, path string) string {
	return strings.TrimSuffix(base, "/") + path
}

// keySet is identity's signing keys, fetched from IDP_BASE_URL and cached
// in the process. Only ES256 keys are kept: EC on P-256, use "sig" or
// none, alg "ES256" or none, with a kid.
type keySet struct {
	url     string
	client  *http.Client
	now     func() time.Time
	timeout time.Duration

	mu          sync.Mutex
	keys        map[string]*ecdsa.PublicKey // by kid
	fetchedAt   time.Time                   // last successful fetch; zero if none
	attemptedAt time.Time                   // start of the last fetch; zero if none
	failedAt    time.Time                   // end of the last fetch, if it failed; zero otherwise
	failure     error                       // that fetch's error
	inflight    *keyFetch
}

type keyFetch struct {
	done chan struct{}
	err  error // set before done is closed
}

func newKeySet(url string, client *http.Client, now func() time.Time) *keySet {
	return &keySet{url: url, client: client, now: now, timeout: jwksTimeout}
}

// key returns the key with id kid. Its error is errKeysUnreachable when the
// keys could not be fetched, or when a fetch is needed and one failed less
// than jwksFailureMemory ago, and errUnknownKey when they were fetched and
// none has that id.
func (s *keySet) key(ctx context.Context, kid string) (*ecdsa.PublicKey, error) {
	s.mu.Lock()
	now := s.now()
	if !s.fetchedAt.IsZero() && now.Sub(s.fetchedAt) < jwksMaxAge {
		if k, ok := s.keys[kid]; ok {
			s.mu.Unlock()
			return k, nil
		}
		// An unknown kid may mean identity has rotated its key. Look again,
		// unless a fetch began moments ago.
		if now.Sub(s.attemptedAt) < jwksCooldown {
			s.mu.Unlock()
			return nil, errUnknownKey
		}
	}
	// A fetch is needed. If one just failed, that is the answer: stale keys
	// are never used, and an outage is not met with a fetch per request.
	if !s.failedAt.IsZero() && now.Sub(s.failedAt) < jwksFailureMemory {
		err := s.failure
		s.mu.Unlock()
		return nil, err
	}
	// Otherwise join the fetch in flight, or start one, still holding the
	// lock the checks above took. Let go between the two, a fetch could end
	// in the gap and be followed at once by another, for a request that its
	// failure or its keys already answer.
	f := s.inflight
	if f == nil {
		f = &keyFetch{done: make(chan struct{})}
		s.inflight = f
		s.attemptedAt = now
		go s.fetch(f)
	}
	s.mu.Unlock()

	if err := f.wait(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if k, ok := s.keys[kid]; ok {
		return k, nil
	}
	return nil, errUnknownKey
}

// wait waits for the fetch, which concurrent callers share and which runs
// on its own deadline, so one caller going away fails no other.
func (f *keyFetch) wait(ctx context.Context) error {
	select {
	case <-f.done:
		return f.err
	case <-ctx.Done():
		return unreachable("gave up waiting for the key set: %v", ctx.Err())
	}
}

func (s *keySet) fetch(f *keyFetch) {
	var keys map[string]*ecdsa.PublicKey
	err := unreachable("the key set fetch did not finish")
	defer func() {
		// Nothing here should panic, but a panic in this goroutine would
		// end the process and leave the waiters waiting.
		if rec := recover(); rec != nil {
			keys, err = nil, unreachable("the key set fetch panicked")
		}
		s.mu.Lock()
		if err == nil {
			s.keys = keys
			s.fetchedAt = s.now()
			s.failedAt, s.failure = time.Time{}, nil
		} else {
			s.failedAt, s.failure = s.now(), err
		}
		s.inflight = nil
		s.mu.Unlock()
		if err != nil {
			// Logged here, once a fetch, not once a request.
			slog.Error("auth: could not fetch identity's keys", "error", err)
		}
		f.err = err
		close(f.done)
	}()
	keys, err = s.download()
}

func (s *keySet) download() (map[string]*ecdsa.PublicKey, error) {
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url, nil)
	if err != nil {
		return nil, unreachable("build the key set request: %v", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, unreachable("fetch the key set: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, unreachable("the key set answered %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, jwksMaxBytes+1))
	if err != nil {
		return nil, unreachable("read the key set: %v", err)
	}
	if len(body) > jwksMaxBytes {
		return nil, unreachable("the key set is over %d bytes", jwksMaxBytes)
	}
	keys, err := parseKeySet(body)
	if err != nil {
		return nil, unreachable("%v", err)
	}
	return keys, nil
}

// parseKeySet reads a JWK set and keeps its usable keys. A set that is not
// one, lists more than jwksMaxKeys entries, or gives two usable keys one kid
// is refused whole. A key it cannot use is skipped: identity may publish
// keys for other purposes.
func parseKeySet(body []byte) (map[string]*ecdsa.PublicKey, error) {
	var doc struct {
		Keys *[]json.RawMessage `json:"keys"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, errors.New("the key set is not a JWK set")
	}
	if doc.Keys == nil {
		return nil, errors.New("the key set has no keys member")
	}
	if len(*doc.Keys) > jwksMaxKeys {
		return nil, fmt.Errorf("the key set lists %d keys, more than %d", len(*doc.Keys), jwksMaxKeys)
	}
	keys := map[string]*ecdsa.PublicKey{}
	for _, raw := range *doc.Keys {
		var members map[string]json.RawMessage
		if err := json.Unmarshal(raw, &members); err != nil || members == nil {
			return nil, errors.New("the key set lists something that is not a key")
		}
		kid, pub, ok := parseJWK(members)
		if !ok {
			continue
		}
		if _, dup := keys[kid]; dup {
			return nil, errors.New("the key set has two keys with one kid")
		}
		keys[kid] = pub
	}
	return keys, nil
}

// parseJWK returns the key if it is a public ES256 signing key with a kid.
func parseJWK(m map[string]json.RawMessage) (string, *ecdsa.PublicKey, bool) {
	str := func(name string) (string, bool) {
		raw, ok := m[name]
		if !ok {
			return "", false
		}
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return "", false
		}
		return s, true
	}
	// absentOr reports whether member name is missing, or is the string
	// want. Present with any other value, of any type, is a no.
	absentOr := func(name, want string) bool {
		if _, present := m[name]; !present {
			return true
		}
		s, ok := str(name)
		return ok && s == want
	}
	kty, _ := str("kty")
	crv, _ := str("crv")
	kid, _ := str("kid")
	if kty != "EC" || crv != "P-256" || kid == "" || !absentOr("use", "sig") || !absentOr("alg", "ES256") {
		return "", nil, false
	}
	if _, private := m["d"]; private {
		// A private key has no place in a published set.
		return "", nil, false
	}
	x, xok := coordinate(str("x"))
	y, yok := coordinate(str("y"))
	if !xok || !yok {
		return "", nil, false
	}
	// ParseUncompressedPublicKey refuses a point that is not on the curve.
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
	if err != nil {
		return "", nil, false
	}
	return kid, pub, true
}

// coordinate decodes a P-256 coordinate: unpadded base64url, exactly 32
// bytes.
func coordinate(s string, ok bool) ([]byte, bool) {
	if !ok {
		return nil, false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil || len(b) != 32 {
		return nil, false
	}
	return b, true
}

// tokenPath is identity's token endpoint, under IDP_BASE_URL.
const tokenPath = "/oauth/token"
