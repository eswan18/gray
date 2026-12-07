package report

import "time"

// The caps (feedback and errors design, decision 9). They bound what Gray
// sends against Sentry's free plan, shared with the owner's other project:
// at most 100 error events a day, about 3,000 a month, and 20 feedbacks a
// day. Kept in memory: the server runs one process, and a restart
// forgetting them costs at most a day's worth.
const (
	serverPerHour         = 60
	serverRepeatAfter     = time.Hour
	browserPerAccountHour = 10
	browserPerHour        = 30
	errorsPerDay          = 100
	feedbackPerAccountHr  = 5
	feedbackPerDay        = 20
	// maxKeys bounds each map of keys (accounts, fingerprints): past it,
	// expired entries are pruned, and if none has expired the event is
	// dropped.
	maxKeys = 1024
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
