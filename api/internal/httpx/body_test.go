package httpx_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/httpx"
)

// heldBody is a body that sends nothing until it is released.
type heldBody struct{ release chan struct{} }

func (b heldBody) Read(p []byte) (int, error) {
	<-b.release
	return 0, io.EOF
}

func bodyRequest(user string, body io.Reader, length int64) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", body)
	r.ContentLength = length
	if user != "" {
		r.Header.Set(keyHeader, user)
	}
	return r
}

// The body is read before the handler runs, and the handler reads the same
// bytes from memory.
func TestBodyBufferHandsOnTheBody(t *testing.T) {
	b := httpx.NewBodyBuffer(4, time.Second)
	var got string
	h := b.Buffer(keyOf)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Zero(t, b.Reading(), "the body was read before the handler ran")
		data, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		got = string(data)
		httpx.NoContent(w)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, bodyRequest("alice", strings.NewReader(`{"title":"x"}`), 13))
	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Equal(t, `{"title":"x"}`, got)
}

// At most perUser bodies of one user are read at once; the next is BUSY at
// once, closing the connection, while a request without a body, and
// another user's, go on.
func TestBodyBufferBoundsEachUser(t *testing.T) {
	b := httpx.NewBodyBuffer(2, time.Minute)
	ran := make(chan struct{}, 10)
	h := b.Buffer(keyOf)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ran <- struct{}{}
		httpx.NoContent(w)
	}))
	held := heldBody{release: make(chan struct{})}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { h.ServeHTTP(httptest.NewRecorder(), bodyRequest("alice", held, 10)) })
	}
	require.Eventually(t, func() bool { return b.Reading() == 2 }, time.Second, time.Millisecond)

	start := time.Now()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, bodyRequest("alice", strings.NewReader("{}"), 2))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	// At once, not after a wait such as the request limiter's 2 s (the held
	// bodies are let go only below), with room for a busy machine.
	assert.Less(t, time.Since(start), time.Second)
	assert.Equal(t, "1", rec.Header().Get("Retry-After"))
	assert.Equal(t, "close", rec.Header().Get("Connection"))
	assert.Contains(t, rec.Body.String(), `"code":"BUSY"`)

	for _, r := range []*http.Request{bodyRequest("alice", http.NoBody, 0), bodyRequest("bob", strings.NewReader("{}"), 2)} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		assert.Equal(t, http.StatusNoContent, rec.Code)
	}
	close(held.release)
	wg.Wait()
	assert.Zero(t, b.Reading())
}

// A body over the cap reaches the handler with the cap's error after
// MaxBodyBytes bytes, so the handler refuses it as before.
func TestBodyBufferKeepsTheCap(t *testing.T) {
	b := httpx.NewBodyBuffer(4, time.Second)
	var n int
	var readErr error
	h := b.Buffer(keyOf)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		n, readErr = len(data), err
		httpx.NoContent(w)
	}))
	size := httpx.MaxBodyBytes + 10
	h.ServeHTTP(httptest.NewRecorder(), bodyRequest("alice", bytes.NewReader(make([]byte, size)), int64(size)))
	var tooBig *http.MaxBytesError
	assert.True(t, errors.As(readErr, &tooBig), "%v", readErr)
	assert.Equal(t, httpx.MaxBodyBytes, n)
}

// A request with a body and no user is the server's bug: 500, never run.
func TestBodyBufferRefusesARequestWithoutAKey(t *testing.T) {
	b := httpx.NewBodyBuffer(4, time.Second)
	ran := false
	h := b.Buffer(keyOf)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { ran = true }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, bodyRequest("", strings.NewReader("{}"), 2).WithContext(context.Background()))
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.False(t, ran)
}
