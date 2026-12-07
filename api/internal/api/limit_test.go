package api_test

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// slowTaskReads makes every read of a task wait, holding its connection,
// until the lock timeout ends it: the owner holds a lock on task_labels,
// which reading a task through gray.tasks_computed needs and GET /me and a
// ping do not. It is what a slow query does to the pool.
func slowTaskReads(t *testing.T, e *env) {
	t.Helper()
	ctx := context.Background()
	lock, err := e.tdb.Owner.Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = lock.Rollback(ctx) })
	_, err = lock.Exec(ctx, `LOCK TABLE gray.task_labels IN ACCESS EXCLUSIVE MODE`)
	require.NoError(t, err)
}

// lockWaiters is how many of gray_app's backends wait on a lock now.
func lockWaiters(t *testing.T, e *env) int {
	t.Helper()
	var n int
	require.NoError(t, e.tdb.App.QueryRow(context.Background(), `
		SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND usename = 'gray_app' AND wait_event_type = 'Lock'`).Scan(&n))
	return n
}

// burst sends n reads of the task at target as c at once, and returns their
// statuses once all have answered.
func burst(c *client, target string, n int) (statuses func() map[int]int) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	got := map[int]int{}
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp := c.do(http.MethodGet, target, nil)
			mu.Lock()
			got[resp.Code]++
			mu.Unlock()
		}()
	}
	return func() map[int]int {
		wg.Wait()
		return got
	}
}

// watch pings the server's pool, as work outside every request slot, and
// counts the lock waiters, every interval until stop is closed, and
// reports each ping's error (nil when the pool found it a connection
// within a second) and the most waiters seen.
func watch(t *testing.T, e *env, interval time.Duration, stop <-chan struct{}) (results func() ([]error, int)) {
	var pings []error
	most := 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			pings = append(pings, e.pool.Ping(ctx))
			cancel()
			most = max(most, lockWaiters(t, e))
			select {
			case <-stop:
				return
			case <-time.After(interval):
			}
		}
	}()
	return func() ([]error, int) {
		<-done
		return pings, most
	}
}

// One user's burst of slow requests holds at most four connections: the
// rest of the burst waits two seconds and is BUSY, and meanwhile another
// user's requests answer promptly, and the pool has connections to spare.
// Before the per-user cap, 150 reads from one user took the whole pool.
func TestOneUsersBurstLeavesThePoolToOthers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	alice, bob := e.user(), e.user()
	var task struct {
		ID string `json:"id"`
	}
	alice.mustDo(t, http.MethodPost, path("tasks"), map[string]string{"title": "read me"}, &task)
	require.Equal(t, http.StatusOK, bob.do(http.MethodGet, path("me"), nil).Code)

	slowTaskReads(t, e)
	stop := make(chan struct{})
	results := watch(t, e, 100*time.Millisecond, stop)
	statuses := burst(alice, path("tasks/"+task.ID), 150)

	// Bob, meanwhile.
	time.Sleep(200 * time.Millisecond)
	var took []time.Duration
	for range 9 {
		start := time.Now()
		resp := bob.do(http.MethodGet, path("me"), nil)
		took = append(took, time.Since(start))
		assert.Equal(t, http.StatusOK, resp.Code, "%s", resp.Body)
		time.Sleep(200 * time.Millisecond)
	}
	got := statuses()
	close(stop)
	pings, most := results()

	slices.Sort(took)
	assert.Less(t, took[len(took)/2], time.Second, "bob's median: %v", took)
	for i, err := range pings {
		assert.NoError(t, err, "ping %d of %d", i+1, len(pings))
	}
	assert.GreaterOrEqual(t, len(pings), 10)
	assert.LessOrEqual(t, most, 4, "alice held more than four connections")
	// Four ran, and the lock timeout ended them; the rest were BUSY.
	assert.Equal(t, map[int]int{http.StatusTooManyRequests: 146, http.StatusServiceUnavailable: 4}, got)
}

// All users together hold at most the pool's size less four, two for
// sign-in's lookups of users and two kept back, so work that takes no
// slot always finds a connection, however many users are busy at once.
func TestBusyUsersLeaveConnectionsSpare(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	type reader struct {
		c    *client
		task string
	}
	var readers []reader
	for range 3 {
		c := e.user()
		var task struct {
			ID string `json:"id"`
		}
		c.mustDo(t, http.MethodPost, path("tasks"), map[string]string{"title": "read me"}, &task)
		readers = append(readers, reader{c, task.ID})
	}

	slowTaskReads(t, e)
	stop := make(chan struct{})
	results := watch(t, e, 100*time.Millisecond, stop)
	var all []func() map[int]int
	for _, r := range readers {
		all = append(all, burst(r.c, path("tasks/"+r.task), 6))
	}
	total := map[int]int{}
	for _, statuses := range all {
		for code, n := range statuses() {
			total[code] += n
		}
	}
	close(stop)
	pings, most := results()

	for i, err := range pings {
		assert.NoError(t, err, "ping %d of %d", i+1, len(pings))
	}
	assert.GreaterOrEqual(t, len(pings), 10)
	assert.LessOrEqual(t, most, 8, "users held more than the pool less four")
	assert.Equal(t, map[int]int{http.StatusTooManyRequests: 10, http.StatusServiceUnavailable: 8}, total)
}

// stall opens a connection to addr and sends a request with a 100-byte body
// as c, but only the first few bytes of the body: a client that sends its
// body slowly, or never.
func stall(t *testing.T, addr string, c *client) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	_, err = fmt.Fprintf(conn, "POST /api/v1/tasks HTTP/1.1\r\nHost: gray.test\r\nAuthorization: Bearer %s\r\n"+
		"Content-Type: application/json\r\nContent-Length: 100\r\n\r\n{\"title\":", c.token)
	require.NoError(t, err)
	return conn
}

// statusOf reads the status of the response on conn, waiting at most wait.
func statusOf(t *testing.T, conn net.Conn, wait time.Duration) (int, time.Duration) {
	t.Helper()
	start := time.Now()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(wait)))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return 0, time.Since(start)
	}
	resp.Body.Close()
	return resp.StatusCode, time.Since(start)
}

// A request's body is read before it takes a request slot, under a short
// read deadline, and only a few at a time per user: so clients that send
// their bodies slowly hold no slot. Three users each stalling four bodies
// do not make another user's prompt request wait or answer BUSY; a fifth
// stalled body of one user is BUSY at once; a request of that user with no
// body is not held up; and each stalled body is refused when the deadline
// passes.
func TestSlowBodiesHoldNoSlots(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")
	slow := []*client{e.user(), e.user(), e.user()}
	prompt := e.user()
	for _, c := range append(slow, prompt) {
		require.Equal(t, http.StatusOK, c.do(http.MethodGet, path("me"), nil).Code)
	}

	start := time.Now()
	var stalled []net.Conn
	for _, c := range slow {
		for range 4 {
			stalled = append(stalled, stall(t, addr, c))
		}
	}
	time.Sleep(300 * time.Millisecond)

	// Another user, at once.
	do := func(c *client, method, target, body string) (int, time.Duration) {
		req, err := http.NewRequest(method, srv.URL+target, strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("Content-Type", "application/json")
		begin := time.Now()
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
		return resp.StatusCode, time.Since(begin)
	}
	code, took := do(prompt, http.MethodPost, path("projects"), `{"name":"prompt"}`)
	assert.Equal(t, http.StatusOK, code)
	assert.Less(t, took, time.Second, "the prompt request waited behind slow bodies")

	// A slow user's request with no body is not held up either.
	code, took = do(slow[0], http.MethodGet, path("me"), "")
	assert.Equal(t, http.StatusOK, code)
	assert.Less(t, took, time.Second)

	// A fifth slow body of one user is BUSY at once.
	fifth := stall(t, addr, slow[0])
	code, took = statusOf(t, fifth, 5*time.Second)
	assert.Equal(t, http.StatusTooManyRequests, code)
	assert.Less(t, took, time.Second)

	// Each stalled body is refused once the read deadline passes.
	for _, conn := range stalled {
		code, _ := statusOf(t, conn, 5*time.Second)
		assert.Equal(t, http.StatusBadRequest, code)
	}
	assert.Less(t, time.Since(start), 4*time.Second, "the bodies were not cut off at their deadline")
}
