package testdb

import (
	"io"
	"net"
	"net/url"
	"sync"
	"testing"
)

// LateHost is an address where a test database cannot be reached yet:
// nothing listens there, so every connection is refused, until Open, after
// which each connection is passed on to the database, as a database's host
// is once a new pod can reach it. A refused connection is what it is at
// once, every time, so a test that waits it out races no time limit.
//
// Its address is one the system chose and freed; Open listens there again,
// which fails the test in the rare case something else took it meanwhile.
type LateHost struct {
	addr, target string

	mu     sync.Mutex
	ln     net.Listener
	conns  map[net.Conn]struct{}
	closed bool
}

// NewLateHost returns a LateHost, not yet open, for the database
// databaseURL names, and closes it, and every connection through it, when t
// ends.
func NewLateHost(t testing.TB, databaseURL string) *LateHost {
	t.Helper()
	u, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatalf("testdb: parse the database's URL: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("testdb: find a free address: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("testdb: free the address: %v", err)
	}
	h := &LateHost{addr: addr, target: u.Host, conns: map[net.Conn]struct{}{}}
	t.Cleanup(h.Close)
	return h
}

// URL is databaseURL with its host and port the LateHost's.
func (h *LateHost) URL(databaseURL string) string {
	u, err := url.Parse(databaseURL)
	if err != nil {
		panic("testdb: parse the database's URL: " + err.Error())
	}
	u.Host = h.addr
	return u.String()
}

// Open starts listening at the address, passing each connection on to the
// database from now on. It may be called from any goroutine; it fails t
// with Errorf, not Fatalf, so that it may.
func (h *LateHost) Open(t testing.TB) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ln != nil || h.closed {
		return
	}
	ln, err := net.Listen("tcp", h.addr)
	if err != nil {
		t.Errorf("testdb: listen again at %s: %v", h.addr, err)
		return
	}
	h.ln = ln
	go h.accept(ln)
}

// Close stops listening and closes every connection through the host.
func (h *LateHost) Close() {
	h.mu.Lock()
	h.closed = true
	ln := h.ln
	conns := make([]net.Conn, 0, len(h.conns))
	for c := range h.conns {
		conns = append(conns, c)
	}
	h.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	for _, c := range conns {
		_ = c.Close()
	}
}

func (h *LateHost) track(c net.Conn, add bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !add {
		delete(h.conns, c)
		return true
	}
	if h.closed {
		return false
	}
	h.conns[c] = struct{}{}
	return true
}

func (h *LateHost) accept(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go h.serve(c)
	}
}

// serve passes one client's connection on to the database, both ways,
// until either side ends it.
func (h *LateHost) serve(client net.Conn) {
	if !h.track(client, true) {
		_ = client.Close()
		return
	}
	defer h.track(client, false)
	defer client.Close()
	server, err := net.Dial("tcp", h.target)
	if err != nil {
		return
	}
	if !h.track(server, true) {
		_ = server.Close()
		return
	}
	defer h.track(server, false)
	defer server.Close()
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(server, client); done <- struct{}{} }()
	go func() { _, _ = io.Copy(client, server); done <- struct{}{} }()
	<-done
}
