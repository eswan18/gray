package testdb

import (
	"net"
	"net/url"
	"sync"
	"testing"
	"time"
)

// Proxy is a TCP proxy in front of a test database that imitates a
// database platform waking a suspended compute, as Neon's does: while the
// proxy is asleep, a new connection is accepted at once, but nothing it
// sends is passed on and nothing is answered until the proxy wakes, so the
// client's connect, and its connect_timeout, wait out the wake. Once
// awake, the proxy passes every connection's bytes both ways, those held
// first included, as they were sent.
//
// A test controls the wake: Sleep holds new connections until Wake, so
// that a test never races a time limit it is not about; SleepFor wakes on
// its own a fixed time after the first connection it held, which a
// measurement by hand uses to imitate a wake of known length. Its counts
// (Stats) say how many connections were made, and how many are held or
// open now, so that a test asserts counts, not times.
type Proxy struct {
	ln     net.Listener
	target string

	mu sync.Mutex
	// awake is closed when the proxy wakes; a new one is made when it
	// sleeps again. A connection held waits on the one it was accepted
	// under.
	awake chan struct{}
	// wakeAfter, when not zero, is how long after the first connection
	// held the proxy wakes by itself (SleepFor).
	wakeAfter time.Duration
	timer     *time.Timer
	stats     ProxyStats
	// changed is closed, and replaced, whenever stats change.
	changed chan struct{}
	conns   map[net.Conn]struct{}
	closed  bool
}

// ProxyStats are a Proxy's counts.
type ProxyStats struct {
	// Accepted is how many connections clients have made to the proxy.
	Accepted int
	// Held is how many of them are held now, waiting for the proxy to wake.
	Held int
	// Open is how many of them are open now, held or passed on.
	Open int
	// Passed is how many have been passed on to the database.
	Passed int
}

// NewProxy starts a proxy, awake, in front of the database databaseURL
// names, and closes it, and every connection through it, when t ends.
func NewProxy(t testing.TB, databaseURL string) *Proxy {
	t.Helper()
	u, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatalf("testdb: parse the database's URL: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("testdb: listen for the proxy: %v", err)
	}
	awake := make(chan struct{})
	close(awake)
	p := &Proxy{ln: ln, target: u.Host, awake: awake, changed: make(chan struct{}), conns: map[net.Conn]struct{}{}}
	go p.accept()
	t.Cleanup(p.Close)
	return p
}

// URL is databaseURL with its host and port the proxy's.
func (p *Proxy) URL(databaseURL string) string {
	u, err := url.Parse(databaseURL)
	if err != nil {
		// NewProxy parsed the same URL; a test passing another is its bug.
		panic("testdb: parse the database's URL: " + err.Error())
	}
	u.Host = p.ln.Addr().String()
	return u.String()
}

// Sleep puts the proxy to sleep: every connection made from now on is held
// until Wake.
func (p *Proxy) Sleep() { p.sleep(0) }

// SleepFor puts the proxy to sleep until d after the first connection it
// then holds, as a compute starts waking on the first connection that asks
// for it: every connection made before the proxy wakes is held until then.
// Wake ends the sleep sooner.
func (p *Proxy) SleepFor(d time.Duration) { p.sleep(d) }

func (p *Proxy) sleep(d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.isAsleep() {
		p.wakeAfter = d
		return
	}
	p.awake = make(chan struct{})
	p.wakeAfter = d
}

// Wake wakes the proxy: every connection held is passed on, and new ones
// are passed on at once.
func (p *Proxy) Wake() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.wakeLocked()
}

func (p *Proxy) wakeLocked() {
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	if p.isAsleep() {
		close(p.awake)
	}
}

func (p *Proxy) isAsleep() bool {
	select {
	case <-p.awake:
		return false
	default:
		return true
	}
}

// Stats are the proxy's counts now.
func (p *Proxy) Stats() ProxyStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats
}

// WaitFor waits until done holds of the proxy's counts, and fails t if it
// does not within wait, which a test gives far more than it needs: the
// wait bounds a hang, never a step's expected time.
func (p *Proxy) WaitFor(t testing.TB, wait time.Duration, what string, done func(ProxyStats) bool) {
	t.Helper()
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	for {
		p.mu.Lock()
		stats, changed := p.stats, p.changed
		p.mu.Unlock()
		if done(stats) {
			return
		}
		select {
		case <-changed:
		case <-timeout.C:
			t.Fatalf("testdb: the proxy's counts never showed %s: %+v", what, stats)
		}
	}
}

// Close stops the proxy and closes every connection through it.
func (p *Proxy) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	p.wakeLocked()
	conns := make([]net.Conn, 0, len(p.conns))
	for c := range p.conns {
		conns = append(conns, c)
	}
	p.mu.Unlock()
	_ = p.ln.Close()
	for _, c := range conns {
		_ = c.Close()
	}
}

// update changes the counts under the lock and tells WaitFor.
func (p *Proxy) update(change func(*ProxyStats)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change(&p.stats)
	close(p.changed)
	p.changed = make(chan struct{})
}

// track adds or removes c from the connections Close closes, and reports
// false when the proxy is closed already, for a connection to close itself.
func (p *Proxy) track(c net.Conn, add bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !add {
		delete(p.conns, c)
		return true
	}
	if p.closed {
		return false
	}
	p.conns[c] = struct{}{}
	return true
}

func (p *Proxy) accept() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		go p.serve(c)
	}
}

// serve is one client connection: held while the proxy sleeps, then passed
// on to the database, its held bytes first.
func (p *Proxy) serve(client net.Conn) {
	if !p.track(client, true) {
		_ = client.Close()
		return
	}
	defer p.track(client, false)
	defer client.Close()

	p.mu.Lock()
	awake := p.awake
	asleep := p.isAsleep()
	if asleep && p.wakeAfter > 0 && p.timer == nil {
		p.timer = time.AfterFunc(p.wakeAfter, p.Wake)
	}
	p.stats.Accepted++
	p.stats.Open++
	if asleep {
		p.stats.Held++
	}
	close(p.changed)
	p.changed = make(chan struct{})
	p.mu.Unlock()
	defer p.update(func(s *ProxyStats) { s.Open-- })

	// The client's bytes are read from the start, so that a client that
	// gives up while held is seen to go; until the proxy wakes, they are
	// kept, not passed on.
	f := &forward{}
	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		f.pump(client)
	}()

	select {
	case <-awake:
	case <-clientDone:
	}
	if asleep {
		p.update(func(s *ProxyStats) { s.Held-- })
	}
	select {
	case <-clientDone:
		return // the client left before it was passed on
	default:
	}
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return
	}

	server, err := net.Dial("tcp", p.target)
	if err != nil {
		return
	}
	defer server.Close()
	if !p.track(server, true) {
		return
	}
	defer p.track(server, false)
	if err := f.connect(server); err != nil {
		return
	}
	p.update(func(s *ProxyStats) { s.Passed++ })
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		buf := make([]byte, 32<<10)
		for {
			n, err := server.Read(buf)
			if n > 0 {
				if _, werr := client.Write(buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	select {
	case <-clientDone:
	case <-serverDone:
	}
}

// forward carries a client's bytes to the database: kept while there is no
// connection to it yet, then written in order, before anything read later.
type forward struct {
	mu      sync.Mutex
	pending []byte
	server  net.Conn
}

// pump reads the client until it ends.
func (f *forward) pump(client net.Conn) {
	buf := make([]byte, 32<<10)
	for {
		n, err := client.Read(buf)
		if n > 0 {
			f.mu.Lock()
			if f.server == nil {
				f.pending = append(f.pending, buf[:n]...)
				f.mu.Unlock()
			} else {
				_, werr := f.server.Write(buf[:n])
				f.mu.Unlock()
				if werr != nil {
					return
				}
			}
		}
		if err != nil {
			return // EOF, a reset or the proxy's close: the client has gone
		}
	}
}

// connect writes what the client sent while held to server, and sends
// what it sends from now on straight there.
func (f *forward) connect(server net.Conn) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.pending) > 0 {
		if _, err := server.Write(f.pending); err != nil {
			return err
		}
		f.pending = nil
	}
	f.server = server
	return nil
}
