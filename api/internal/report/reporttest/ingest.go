// Package reporttest is a fake Sentry ingest for tests: an HTTP server on
// loopback that records every envelope it is sent and answers as the test
// says. Nothing a test runs reaches the real Sentry: its DSN names this
// server, with a key made at run time. Only tests import it.
package reporttest

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Project is the fake's project id.
const Project = "42"

// Item is one item of an envelope: its header and its payload.
type Item struct {
	Header  map[string]any
	Payload []byte
}

// Type is the item's type ("event", "feedback").
func (it Item) Type() string { s, _ := it.Header["type"].(string); return s }

// JSON is the payload decoded.
func (it Item) JSON(t testing.TB) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(it.Payload, &v); err != nil {
		t.Fatalf("reporttest: an item's payload is not JSON: %v", err)
	}
	return v
}

// Envelope is what one request carried.
type Envelope struct {
	// Raw is the request's whole body, and Auth its X-Sentry-Auth.
	Raw         []byte
	Auth        string
	ContentType string
	Header      map[string]any
	Items       []Item
}

// Ingest is the fake. Make it with New; it closes when the test ends.
type Ingest struct {
	srv *httptest.Server
	key string

	mu     sync.Mutex
	got    []Envelope
	status int
	header http.Header
	hold   chan struct{}
	bad    []string
}

// New starts a fake ingest on loopback, answering 200 until told
// otherwise.
func New(t testing.TB) *Ingest {
	t.Helper()
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	in := &Ingest{key: hex.EncodeToString(b), status: http.StatusOK}
	in.srv = httptest.NewServer(http.HandlerFunc(in.serve))
	t.Cleanup(func() {
		in.Release()
		in.srv.Close()
		in.mu.Lock()
		defer in.mu.Unlock()
		for _, b := range in.bad {
			t.Errorf("reporttest: %s", b)
		}
	})
	return in
}

// DSN is a DSN that names this ingest: http, on loopback, which only a
// loopback host may use.
func (in *Ingest) DSN() string {
	return strings.Replace(in.srv.URL, "http://", "http://"+in.key+"@", 1) + "/" + Project
}

// Key is the DSN's key, which every request must carry.
func (in *Ingest) Key() string { return in.key }

// Answer makes the ingest answer status, with header, from now on.
func (in *Ingest) Answer(status int, header http.Header) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.status, in.header = status, header
}

// Hold makes every request wait, unanswered, until Release.
func (in *Ingest) Hold() {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.hold == nil {
		in.hold = make(chan struct{})
	}
}

// Release answers every held request, and holds no more.
func (in *Ingest) Release() {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.hold != nil {
		close(in.hold)
		in.hold = nil
	}
}

// Envelopes is every envelope received so far, in order.
func (in *Ingest) Envelopes() []Envelope {
	in.mu.Lock()
	defer in.mu.Unlock()
	return append([]Envelope(nil), in.got...)
}

// WaitFor waits, at most a minute, until n envelopes have arrived, and
// returns them; it fails the test otherwise.
func (in *Ingest) WaitFor(t testing.TB, n int) []Envelope {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		got := in.Envelopes()
		if len(got) >= n {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("reporttest: %d envelopes arrived, not %d", len(got), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (in *Ingest) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	env, err := parse(body)
	in.mu.Lock()
	if r.Method != http.MethodPost || r.URL.Path != "/api/"+Project+"/envelope/" {
		in.bad = append(in.bad, fmt.Sprintf("a request to %s %s, not the envelope endpoint", r.Method, r.URL.Path))
	}
	auth := r.Header.Get("X-Sentry-Auth")
	if !strings.Contains(auth, "sentry_key="+in.key) || !strings.HasPrefix(auth, "Sentry sentry_version=7") {
		in.bad = append(in.bad, "a request without the DSN's key in X-Sentry-Auth")
	}
	if err != nil {
		in.bad = append(in.bad, "an envelope that does not parse: "+err.Error())
	}
	env.Raw, env.Auth, env.ContentType = body, auth, r.Header.Get("Content-Type")
	in.got = append(in.got, env)
	status, header, hold := in.status, in.header, in.hold
	in.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-r.Context().Done():
			return
		}
	}
	for k, vs := range header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(status)
	if status == http.StatusOK {
		_, _ = w.Write([]byte(`{"id":"` + fmt.Sprint(env.Header["event_id"]) + `"}`))
	}
}

// parse reads an envelope: a header line, then for each item a header
// line and its payload, of the header's length when it gives one.
func parse(body []byte) (Envelope, error) {
	var env Envelope
	rd := bufio.NewReader(bytes.NewReader(body))
	line, err := rd.ReadBytes('\n')
	if err != nil {
		return env, fmt.Errorf("no header line")
	}
	if err := json.Unmarshal(line, &env.Header); err != nil {
		return env, fmt.Errorf("the header is not JSON")
	}
	for {
		line, err := rd.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) == 0 {
			if err != nil {
				return env, nil
			}
			continue
		}
		var it Item
		if err := json.Unmarshal(line, &it.Header); err != nil {
			return env, fmt.Errorf("an item's header is not JSON")
		}
		n, ok := it.Header["length"].(float64)
		if !ok {
			return env, fmt.Errorf("an item without a length")
		}
		it.Payload = make([]byte, int(n))
		if _, err := io.ReadFull(rd, it.Payload); err != nil {
			return env, fmt.Errorf("an item shorter than its length %d", int(n))
		}
		env.Items = append(env.Items, it)
	}
}
