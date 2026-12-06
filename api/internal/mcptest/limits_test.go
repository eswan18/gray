package mcptest

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// holdTask locks the task's row as the owner, so that every write of it
// waits, holding its request slot, until release is called (or the waits
// reach the 5-second lock timeout every transaction sets).
func holdTask(t *testing.T, h *Harness, id string) (release func()) {
	t.Helper()
	ctx := context.Background()
	tx, err := h.DB.Owner.Begin(ctx)
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `SELECT 1 FROM gray.tasks WHERE id = $1 FOR UPDATE`, id)
	require.NoError(t, err)
	var once sync.Once
	release = func() { once.Do(func() { _ = tx.Rollback(ctx) }) }
	t.Cleanup(release)
	return release
}

// waiting is how many backends wait for a lock now, as pg_locks, which any
// role may read, shows them.
func waiting(t *testing.T, h *Harness) int {
	t.Helper()
	var n int
	require.NoError(t, h.DB.Owner.QueryRow(context.Background(),
		`SELECT count(DISTINCT pid) FROM pg_locks WHERE NOT granted`).Scan(&n))
	return n
}

// A tool call takes one of its user's request slots, the very slots the
// CLI's and the web app's requests take: with four requests of the person
// in flight, three tool calls and one of the CLI's, a fifth tool call waits
// its two seconds and is BUSY, having run nothing; tools/list, which takes
// no slot, answers at once meanwhile; and the four then finish.
func TestToolCallsShareTheUsersRequestSlots(t *testing.T) {
	h := New(t)
	s := seed(t, h, "gray:read gray:write")
	release := holdTask(t, h, s.task.ID.String())

	var wg sync.WaitGroup
	results := make([]string, 4)
	for i := range 3 {
		session := s.Connect(Legacy)
		wg.Go(func() {
			res := Call(t, session, "update_task", map[string]any{"task": s.task.ID.String(), "priority": 2})
			results[i] = Text(t, res)
		})
	}
	cliToken := h.IDP.BearerToken(s.Sub, "gray:read gray:write")
	wg.Go(func() {
		req, err := http.NewRequest(http.MethodPatch, h.URL+"/api/v1/tasks/"+s.task.ID.String(), strings.NewReader(`{"priority":3}`))
		if !assert.NoError(t, err) {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+cliToken)
		res, err := http.DefaultClient.Do(req)
		if assert.NoError(t, err) {
			results[3] = res.Status
			_ = res.Body.Close()
		}
	})
	require.Eventually(t, func() bool { return waiting(t, h) == 4 }, 4*time.Second, 10*time.Millisecond,
		"the four requests never all waited on the task")

	session := s.Connect(Modern)
	start := time.Now()
	list, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	assert.Len(t, list.Tools, 24)
	assert.Less(t, time.Since(start), time.Second, "tools/list takes no slot")

	start = time.Now()
	text := Fails(t, Call(t, session, "list_projects", nil))
	waited := time.Since(start)
	release()
	assert.Equal(t, "Too many requests at once; try again in a moment\nNothing was done; try again in a moment", text)
	assert.GreaterOrEqual(t, waited, 2*time.Second, "it waited for a slot")

	wg.Wait()
	for i := range 3 {
		assert.True(t, strings.HasPrefix(results[i], "Changed task "), "%d: %s", i, results[i])
	}
	assert.Equal(t, "200 OK", results[3])
}

// The request's end reaches the database: a tool call whose client goes
// away while its statement waits has the statement cancelled at once, long
// before the lock timeout would end it.
func TestAToolCallsEndStopsItsStatement(t *testing.T) {
	h := New(t)
	s := seed(t, h, "gray:read gray:write")
	holdTask(t, h, s.task.ID.String())
	session := s.Connect(Legacy)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := session.CallTool(ctx, callParams("update_task", map[string]any{"task": s.task.ShortID, "priority": 2}))
		done <- err
	}()
	require.Eventually(t, func() bool { return waiting(t, h) == 1 }, 4*time.Second, 10*time.Millisecond)
	cancel()
	start := time.Now()
	require.Eventually(t, func() bool { return waiting(t, h) == 0 }, 4*time.Second, 10*time.Millisecond,
		"the statement still waits after its call ended")
	assert.Less(t, time.Since(start), 4*time.Second, "cancelled, not timed out")
	<-done

	var priority int
	require.NoError(t, h.DB.Owner.QueryRow(context.Background(), `SELECT priority FROM gray.tasks WHERE id = $1`,
		s.task.ID).Scan(&priority))
	assert.Equal(t, 1, priority, "the change was not made")
}
