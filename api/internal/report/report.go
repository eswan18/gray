// Package report sends the server's errors, the browser's, people's
// feedback and the owners' notices of requests for access to Sentry. The browser never talks to Sentry: it sends to the
// server, which holds the DSN.
//
// What leaves is decided here alone, by the event types of event.go and
// the four functions that fill them: serverEvent (a log record at ERROR),
// browserEvent, feedbackEvent and accessEvent. Nothing of a person's tasks, no token,
// cookie, header, query string, path or error text is among their fields
// (TestNothingForbiddenLeaves).
//
// Envelopes are written by hand and sent to the DSN's endpoint only: errors
// and notices of requests for access through a queue of queueSize, one
// goroutine, no retry; feedback
// synchronously, so that its route can say whether Sentry took it. A nil
// *Reporter is reporting turned off: every method does nothing, and
// Feedback answers ErrOff.
package report

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// queueSize is the most error envelopes waiting to be sent; one more
	// is dropped and counted.
	queueSize = 32
	// maxEnvelope is the largest envelope sent; a larger one is dropped.
	maxEnvelope = 64 << 10
	// sendTimeout bounds one send, background or feedback.
	sendTimeout = 5 * time.Second
	// maxPause bounds how long a 429 stops background sending.
	maxPause = time.Hour
	// feedbackInFlight is the most feedbacks sent at once.
	feedbackInFlight = 2
	// dropLogEvery is how often, at most, the count of dropped events is
	// logged.
	dropLogEvery = time.Minute
)

// The errors Feedback returns.
var (
	// ErrOff: reporting is off; nothing was sent.
	ErrOff = errors.New("report: reporting is off")
	// ErrBusy: the writer's budget, or the feedbacks in flight, are spent.
	ErrBusy = errors.New("report: too many reports just now")
	// ErrNotSent: Sentry refused it or could not be reached; nothing
	// arrived.
	ErrNotSent = errors.New("report: the report was not sent")
	// ErrNoAnswer: it was sent and Sentry did not answer in time; it may
	// or may not have arrived.
	ErrNoAnswer = errors.New("report: no answer from Sentry")
)

// Options are what New needs.
type Options struct {
	DSN DSN
	// Version is the build (main.version); the release is gray@Version.
	Version string
	// Environment is ENV.
	Environment string
	// AppBaseURL is the app's origin, whose /assets/ files a browser frame
	// may name.
	AppBaseURL string
	// Client sends; nil is the sender's own (newClient). Tests give theirs.
	Client *http.Client
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

// Reporter sends events and feedback to one DSN. Make it with New, and
// Close it once the server has stopped serving.
type Reporter struct {
	dsn         DSN
	release     string
	version     string
	environment string
	appBase     string
	client      *http.Client
	now         func() time.Time

	// qmu guards closed against queue's close: enqueue sends only while
	// it holds a read lock and closed is false.
	qmu       sync.RWMutex
	closed    bool
	queue     chan []byte
	stopped   chan struct{}
	abandoned atomic.Bool

	// dropped counts events lost on their way (a full queue, a pause, a
	// failed send); capped those a cap held back.
	dropped   atomic.Int64
	capped    atomic.Int64
	feedbacks chan struct{}

	mu          sync.Mutex
	pausedUntil time.Time
	lastDropLog time.Time
	// droppedLogged is dropped as last logged.
	droppedLogged  int64
	server         *window
	serverDay      *window
	repeats        *windows
	browserHourBy  *windows
	browserDayBy   *windows
	browserDay     *window
	feedbackHourBy *windows
	feedbackDayBy  *windows
	feedbackDay    *window
	accessDay      *window
}

// New starts a Reporter for o.DSN: one goroutine, which waits on the
// queue and touches nothing else.
func New(o Options) *Reporter {
	now := o.Now
	if now == nil {
		now = time.Now
	}
	client := o.Client
	if client == nil {
		client = newClient()
	}
	r := &Reporter{
		dsn:            o.DSN,
		version:        o.Version,
		release:        "gray@" + o.Version,
		environment:    o.Environment,
		appBase:        strings.TrimSuffix(o.AppBaseURL, "/"),
		client:         client,
		now:            now,
		queue:          make(chan []byte, queueSize),
		stopped:        make(chan struct{}),
		feedbacks:      make(chan struct{}, feedbackInFlight),
		server:         newWindow(serverPerHour, time.Hour),
		serverDay:      newWindow(serverPerDay, 24*time.Hour),
		repeats:        newWindows(1, serverRepeatAfter),
		browserHourBy:  newWindows(browserPerPersonHour, time.Hour),
		browserDayBy:   newWindows(browserPerPersonDay, 24*time.Hour),
		browserDay:     newWindow(browserPerDay, 24*time.Hour),
		feedbackHourBy: newWindows(feedbackPerPersonHr, time.Hour),
		feedbackDayBy:  newWindows(feedbackPerPersonDay, 24*time.Hour),
		feedbackDay:    newWindow(feedbackPerDay, 24*time.Hour),
		accessDay:      newWindow(accessPerDay, 24*time.Hour),
	}
	go r.run()
	return r
}

// newClient is the sender's HTTP client: its own transport, no proxy from
// the environment, at most two connections, no redirect followed, so that
// nothing is sent anywhere but the DSN's endpoint.
func newClient() *http.Client {
	return &http.Client{
		Timeout: sendTimeout,
		Transport: &http.Transport{
			Proxy:               nil,
			MaxConnsPerHost:     2,
			MaxIdleConnsPerHost: 2,
			IdleConnTimeout:     90 * time.Second,
			TLSHandshakeTimeout: sendTimeout,
			TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
			ForceAttemptHTTP2:   true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// On reports whether r sends anything: false for a nil Reporter.
func (r *Reporter) On() bool { return r != nil }

// sdkInfo names the sender in every event and envelope.
func (r *Reporter) sdkInfo() sdk { return sdk{Name: "gray.server", Version: r.version} }

// base is an event's common fields.
func (r *Reporter) base(platform, level string) event {
	return event{
		EventID:     newEventID(),
		Timestamp:   timestamp(r.now()),
		Platform:    platform,
		Level:       level,
		Release:     r.release,
		Environment: r.environment,
		Tags:        tags{},
		SDK:         r.sdkInfo(),
	}
}

// enqueue puts an error event on the queue, or drops and counts it: when
// the queue is full, closed, or paused by a 429, and a browser's when
// only serverReserve places are left. It never waits.
func (r *Reporter) enqueue(ev event, fromBrowser bool) {
	r.enqueueItem("event", ev, fromBrowser)
}

// enqueueItem is enqueue for an item of type itemType ("event" or
// "feedback").
func (r *Reporter) enqueueItem(itemType string, ev event, fromBrowser bool) {
	body, err := envelope(itemType, ev, r.now())
	if err != nil || len(body) > maxEnvelope {
		r.dropped.Add(1)
		return
	}
	r.mu.Lock()
	paused := r.now().Before(r.pausedUntil)
	r.mu.Unlock()
	r.qmu.RLock()
	defer r.qmu.RUnlock()
	if r.closed || paused || fromBrowser && len(r.queue) >= queueSize-serverReserve {
		r.dropped.Add(1)
		return
	}
	select {
	case r.queue <- body:
	default:
		r.dropped.Add(1)
	}
}

// run sends what the queue holds, one at a time, until Close.
func (r *Reporter) run() {
	defer close(r.stopped)
	for body := range r.queue {
		if r.abandoned.Load() {
			r.dropped.Add(1)
			continue
		}
		r.sendQueued(body)
	}
	r.logDrops(true)
}

// sendQueued sends one background envelope: dropped while a 429's pause
// lasts, never retried. A panic here is recovered: it would otherwise end
// the process.
func (r *Reporter) sendQueued(body []byte) {
	defer func() {
		if rec := recover(); rec != nil {
			r.dropped.Add(1)
			slog.Warn("report: panic while sending an event", "panic_type", fmt.Sprintf("%T", rec))
		}
	}()
	r.logDrops(false)
	r.mu.Lock()
	paused := r.now().Before(r.pausedUntil)
	r.mu.Unlock()
	if paused {
		r.dropped.Add(1)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), sendTimeout)
	defer cancel()
	if _, err := r.send(ctx, body); err != nil {
		r.dropped.Add(1)
	}
}

// logDrops logs how many events were dropped since it last did, at most
// once a minute unless final.
func (r *Reporter) logDrops(final bool) {
	r.mu.Lock()
	now := r.now()
	due := final || now.Sub(r.lastDropLog) >= dropLogEvery
	if due {
		r.lastDropLog = now
	}
	r.mu.Unlock()
	if !due {
		return
	}
	dropped, capped := r.dropped.Load(), r.capped.Load()
	r.mu.Lock()
	n := dropped + capped - r.droppedLogged
	r.droppedLogged = dropped + capped
	r.mu.Unlock()
	if n > 0 {
		slog.Warn("report: events were not sent", "since_last", n, "dropped", dropped, "capped", capped)
	}
}

// send posts one envelope and reads Sentry's answer: nil for 200, and
// otherwise ErrNotSent, or ErrNoAnswer when the request was written and
// no answer came. A 429 pauses background sending for its Retry-After.
func (r *Reporter) send(ctx context.Context, body []byte) (int, error) {
	var wrote atomic.Bool
	trace := &httptrace.ClientTrace{WroteRequest: func(httptrace.WroteRequestInfo) { wrote.Store(true) }}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodPost,
		r.dsn.Endpoint(), bytes.NewReader(body))
	if err != nil {
		return 0, ErrNotSent
	}
	client := "gray-server/" + r.version
	req.Header.Set("Content-Type", "application/x-sentry-envelope")
	req.Header.Set("User-Agent", client)
	req.Header.Set("X-Sentry-Auth", r.dsn.auth(client))
	resp, err := r.client.Do(req)
	if err != nil {
		if wrote.Load() {
			return 0, ErrNoAnswer
		}
		return 0, ErrNotSent
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
		return resp.StatusCode, nil
	case resp.StatusCode == http.StatusTooManyRequests:
		r.pause(resp.Header)
	}
	return resp.StatusCode, ErrNotSent
}

// pause stops background sending for a 429's Retry-After, or the first
// limit of X-Sentry-Rate-Limits, at most maxPause; a minute when neither
// says.
func (r *Reporter) pause(h http.Header) {
	d := time.Minute
	if s, err := strconv.Atoi(strings.TrimSpace(h.Get("Retry-After"))); err == nil && s > 0 {
		d = time.Duration(s) * time.Second
	} else if limits := h.Get("X-Sentry-Rate-Limits"); limits != "" {
		first, _, _ := strings.Cut(limits, ":")
		if s, err := strconv.Atoi(strings.TrimSpace(first)); err == nil && s > 0 {
			d = time.Duration(s) * time.Second
		}
	}
	d = min(d, maxPause)
	r.mu.Lock()
	if until := r.now().Add(d); until.After(r.pausedUntil) {
		r.pausedUntil = until
	}
	r.mu.Unlock()
}

// Close stops taking events and waits, until ctx ends, for the queue to
// be sent; what is left then is dropped with the goroutine still
// finishing its one send. Safe to call more than once.
func (r *Reporter) Close(ctx context.Context) {
	if r == nil {
		return
	}
	r.qmu.Lock()
	if !r.closed {
		r.closed = true
		close(r.queue)
	}
	r.qmu.Unlock()
	select {
	case <-r.stopped:
	case <-ctx.Done():
		r.abandoned.Store(true)
	}
}

// Dropped is how many events were lost on their way since New, and
// Capped how many a cap held back.
func (r *Reporter) Dropped() int64 { return r.dropped.Load() }

// Capped is how many events a cap held back since New.
func (r *Reporter) Capped() int64 { return r.capped.Load() }
