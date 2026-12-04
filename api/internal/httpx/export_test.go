package httpx

// HeldBy is how many of key's own slots are taken now, by requests in
// flight and by requests that took one and wait for one of the total: a
// count the tests read where a request's place in the limiter matters.
func (l *RequestLimiter) HeldBy(key string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if u := l.users[key]; u != nil {
		return len(u.slots)
	}
	return 0
}
