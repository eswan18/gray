package api_test

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// slowTaskReads makes every read of a task wait, holding its connection,
// until the lock timeout ends it: the owner holds a lock on task_labels,
// which reading a task through gray.tasks_computed needs and GET /me and
// the health check do not. It is what a slow query does to the pool.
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

// watch polls GET /api/health and the lock waiters every interval until
// stop is closed, and reports every health status and the most waiters
// seen.
func watch(t *testing.T, e *env, interval time.Duration, stop <-chan struct{}) (results func() ([]int, int)) {
	var health []int
	most := 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			health = append(health, e.anon().do(http.MethodGet, "/api/health", nil).Code)
			most = max(most, lockWaiters(t, e))
			select {
			case <-stop:
				return
			case <-time.After(interval):
			}
		}
	}()
	return func() ([]int, int) {
		<-done
		return health, most
	}
}

// One user's burst of slow requests holds at most four connections: the
// rest of the burst waits two seconds and is BUSY, and meanwhile another
// user's requests and the readiness probe answer promptly. Before the
// per-user cap, 150 reads from one user took the whole pool and failed the
// health check every time.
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
	health, most := results()

	slices.Sort(took)
	assert.Less(t, took[len(took)/2], time.Second, "bob's median: %v", took)
	for i, code := range health {
		assert.Equal(t, http.StatusOK, code, "health check %d of %d", i+1, len(health))
	}
	assert.GreaterOrEqual(t, len(health), 10)
	assert.LessOrEqual(t, most, 4, "alice held more than four connections")
	// Four ran, and the lock timeout ended them; the rest were BUSY.
	assert.Equal(t, map[int]int{http.StatusTooManyRequests: 146, http.StatusServiceUnavailable: 4}, got)
}

// All users together hold at most the pool's size less two, so the
// readiness probe, and sign-in, which take no slot, always find a
// connection, however many users are busy at once.
func TestBusyUsersLeaveConnectionsForHealth(t *testing.T) {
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
	health, most := results()

	for i, code := range health {
		assert.Equal(t, http.StatusOK, code, "health check %d of %d", i+1, len(health))
	}
	assert.GreaterOrEqual(t, len(health), 10)
	assert.LessOrEqual(t, most, 10, "users held more than the pool less two")
	assert.Equal(t, map[int]int{http.StatusTooManyRequests: 8, http.StatusServiceUnavailable: 10}, total)
}
