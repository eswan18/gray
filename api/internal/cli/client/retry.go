package client

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// kind says whether a request may be sent again when the server answers
// TIMEOUT (the retry policy of the plan's Global Constraints).
type kind int

const (
	// read is a GET: it changes nothing.
	read kind = iota + 1
	// repeatable changes something, but sending it twice changes nothing
	// more than sending it once: a PATCH, PUT labels, complete and skip
	// with an occurrence date, and POST /filters/validate.
	repeatable
	// once is every other write: a create, reopen, move, a delete, a
	// feedback, and complete or skip without an occurrence date. Sent twice it applies
	// twice, or answers the second time in a way that hides what the first
	// did, so after TIMEOUT its outcome is unknown and it is not sent again.
	once
)

// The bounds of a Retry-After wait.
const (
	maxRetryAfter     = 10 * time.Second
	defaultRetryAfter = time.Second
)

// retryAfter reads a Retry-After value, whole seconds or an HTTP date, as a
// wait held to between 0 and 10 seconds. A missing or unreadable value is 1
// second. now is the clock a date is read against.
func retryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return defaultRetryAfter
	}
	if allDigits(value) {
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil || n > int64(maxRetryAfter/time.Second) {
			return maxRetryAfter // too large to read is large
		}
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(value); err == nil {
		return min(max(t.Sub(now), 0), maxRetryAfter)
	}
	return defaultRetryAfter
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// shouldRetry reports whether an answer with status and code is sent again
// after Retry-After: BUSY for any request, since the server did nothing
// with it, and TIMEOUT only for one that is safe to repeat.
func shouldRetry(status int, code string, k kind) bool {
	switch {
	case status == http.StatusTooManyRequests && code == CodeBusy:
		return true
	case status == http.StatusServiceUnavailable && code == CodeTimeout:
		return k != once
	}
	return false
}

// sleep waits d, or until ctx ends, when it returns ctx's error.
func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
