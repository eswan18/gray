package report

import "time"

// The caps (feedback and errors design, decision 9). They bound what Gray
// sends against Sentry's free plan, shared with the owner's other project,
// and keep any one source from spending another's: the server's errors,
// the browser's and feedback each have budgets of their own, so that no
// amount of browser traffic stops a server error being sent, and each
// person's are well below the day's in all, so that no one account spends
// the day for everyone. A person is keyed by their Gray user id, which
// every signed-in caller has, browser or command line; it is the
// limiter's key alone and never sent.
//
//	server errors:  60 an hour, 70 a day; one a fingerprint an hour
//	browser errors: 10 an hour and 20 a day a person; 30 a day in all
//	feedback:       5 an hour and 10 a day a person; 20 a day in all
//
// At most 100 error events and 20 feedbacks a day: about 3,000 and 600 a
// month. Kept in memory: the server runs one process, and a restart
// forgetting them costs at most a day's worth.
const (
	serverPerHour        = 60
	serverPerDay         = 70
	serverRepeatAfter    = time.Hour
	browserPerPersonHour = 10
	browserPerPersonDay  = 20
	browserPerDay        = 30
	feedbackPerPersonHr  = 5
	feedbackPerPersonDay = 10
	feedbackPerDay       = 20
	// maxKeys bounds each map of keys (people, fingerprints): past it,
	// entries whose window has ended are pruned, and if none has, what
	// asked is refused. People are signed-in accounts, which the sign-in
	// allowlist bounds; whatever their number, each map holds at most
	// maxKeys small entries, each gone a day after its first use.
	maxKeys = 1024
	// serverReserve is how much of the queue only server errors may fill:
	// a burst of the browser's leaves room for them.
	serverReserve = 16
)

// window counts what was taken in a fixed window of period, which starts
// at the first take after the last one ended.
type window struct {
	limit  int
	period time.Duration
	start  time.Time
	used   int
}

func newWindow(limit int, period time.Duration) *window {
	return &window{limit: limit, period: period}
}

// take takes one at now, and reports whether there was one to take.
func (w *window) take(now time.Time) bool {
	if w.start.IsZero() || !now.Before(w.start.Add(w.period)) {
		w.start, w.used = now, 0
	}
	if w.used >= w.limit {
		return false
	}
	w.used++
	return true
}

// can reports whether take would succeed at now, taking nothing.
func (w *window) can(now time.Time) bool {
	return w.start.IsZero() || !now.Before(w.start.Add(w.period)) || w.used < w.limit
}

// ended reports whether w's window has ended at now.
func (w *window) ended(now time.Time) bool { return !now.Before(w.start.Add(w.period)) }

// windows are a window per key, each limit in period.
type windows struct {
	limit  int
	period time.Duration
	byKey  map[string]*window
}

func newWindows(limit int, period time.Duration) *windows {
	return &windows{limit: limit, period: period, byKey: map[string]*window{}}
}

// get is key's window, made if need be; nil when the map is full of
// windows still running.
func (ws *windows) get(key string, now time.Time) *window {
	if w, ok := ws.byKey[key]; ok {
		return w
	}
	if len(ws.byKey) >= maxKeys {
		for k, w := range ws.byKey {
			if w.ended(now) {
				delete(ws.byKey, k)
			}
		}
		if len(ws.byKey) >= maxKeys {
			return nil
		}
	}
	w := newWindow(ws.limit, ws.period)
	ws.byKey[key] = w
	return w
}

// takeAll takes one from each window when every one has one, and nothing
// otherwise: a refusal by one cap spends none of the others.
func takeAll(now time.Time, ws ...*window) bool {
	for _, w := range ws {
		if w == nil || !w.can(now) {
			return false
		}
	}
	for _, w := range ws {
		w.take(now)
	}
	return true
}
