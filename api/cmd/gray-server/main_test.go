package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/migrate"
)

// bufferLogger returns a logger that writes to the returned buffer.
func bufferLogger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, nil)), &buf
}

// blockingUp is an upFunc that, like golang-migrate applying a migration,
// ignores its context and returns only when the test ends.
func blockingUp(t *testing.T) upFunc {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	return func(context.Context, string) error {
		<-release
		return nil
	}
}

func TestRunMigrateSucceeds(t *testing.T) {
	logger, logs := bufferLogger()
	code := runMigrate(context.Background(), logger, "unused", time.Minute,
		func(context.Context, string) error { return nil })
	assert.Equal(t, 0, code)
	assert.Contains(t, logs.String(), "database is up to date")
}

func TestRunMigrateFails(t *testing.T) {
	logger, logs := bufferLogger()
	code := runMigrate(context.Background(), logger, "unused", time.Minute,
		func(context.Context, string) error { return errors.New("injected failure") })
	assert.Equal(t, 1, code)
	assert.Contains(t, logs.String(), "migration failed")
	assert.Contains(t, logs.String(), "injected failure")
}

// The deadline ends the command even while up ignores its context.
func TestRunMigrateTimesOut(t *testing.T) {
	logger, logs := bufferLogger()
	started := time.Now()
	code := runMigrate(context.Background(), logger, "unused", 50*time.Millisecond, blockingUp(t))
	assert.Equal(t, 1, code)
	assert.Less(t, time.Since(started), 10*time.Second)
	assert.Contains(t, logs.String(), "migration timed out")
}

func TestRunMigrateCancelled(t *testing.T) {
	logger, logs := bufferLogger()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	code := runMigrate(ctx, logger, "unused", time.Minute, blockingUp(t))
	assert.Equal(t, 1, code)
	assert.Contains(t, logs.String(), "migration cancelled")
}

// silentServer listens on a loopback port and accepts connections without
// ever answering, as a database host that has stopped responding would. Each
// accepted connection is announced on the returned channel.
func silentServer(t *testing.T) (addr string, accepted <-chan struct{}) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	announce := make(chan struct{}, 16)
	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, conn)
			mu.Unlock()
			select {
			case announce <- struct{}{}:
			default:
			}
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, conn := range conns {
			_ = conn.Close()
		}
	})
	return ln.Addr().String(), announce
}

// silentServerURL returns a connection string, with a password generated
// now, to a silentServer.
func silentServerURL(t *testing.T) (databaseURL, password string, accepted <-chan struct{}) {
	t.Helper()
	b := make([]byte, 16)
	_, err := rand.Read(b)
	require.NoError(t, err)
	password = hex.EncodeToString(b)
	addr, accepted := silentServer(t)
	return fmt.Sprintf("postgres://gray_test:%s@%s/gray_test", password, addr), password, accepted
}

// The real migrate.Up gives up on a host that never answers once the
// deadline passes, and nothing logged names the password or the connection
// string.
func TestRunMigrateTimesOutOnSilentHost(t *testing.T) {
	databaseURL, password, _ := silentServerURL(t)
	logger, logs := bufferLogger()
	started := time.Now()
	code := runMigrate(context.Background(), logger, databaseURL, 200*time.Millisecond, migrate.Up)
	assert.Equal(t, 1, code)
	assert.Less(t, time.Since(started), 10*time.Second)
	assert.Contains(t, logs.String(), "migration timed out")
	assert.NotContains(t, logs.String(), password)
	assert.NotContains(t, logs.String(), databaseURL)
}

// SIGINT and SIGTERM end the migrate command with exit code 1. The signal is
// sent only once the command is connecting, after it has started handling
// signals, so it cannot reach the test binary's default handler.
func TestRunStopsOnSignal(t *testing.T) {
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			databaseURL, _, accepted := silentServerURL(t)
			t.Setenv("DATABASE_URL", databaseURL)

			code := make(chan int, 1)
			go func() { code <- run([]string{"migrate"}) }()
			select {
			case <-accepted:
			case <-time.After(30 * time.Second):
				t.Fatal("the migrate command never connected")
			}
			self, err := os.FindProcess(os.Getpid())
			require.NoError(t, err)
			require.NoError(t, self.Signal(sig))

			select {
			case got := <-code:
				assert.Equal(t, 1, got)
			case <-time.After(30 * time.Second):
				t.Fatal("the migrate command did not stop on the signal")
			}
		})
	}
}
