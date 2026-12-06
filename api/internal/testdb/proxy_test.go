package testdb_test

import (
	"bufio"
	"io"
	"net"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/testdb"
)

// hang bounds a wait only a bug reaches.
const hang = time.Minute

// echo is a TCP server that sends back every line it reads, standing in
// for the database behind a proxy; its URL is a connection string to it.
func echo(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}()
		}
	}()
	return "postgres://u@" + ln.Addr().String() + "/d"
}

// dial connects to the proxy that u names.
func dial(t *testing.T, u string) net.Conn {
	t.Helper()
	parsed, err := url.Parse(u)
	require.NoError(t, err)
	c, err := net.Dial("tcp", parsed.Host)
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	require.NoError(t, c.SetDeadline(time.Now().Add(hang)))
	return c
}

func readLine(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	line, err := r.ReadString('\n')
	require.NoError(t, err)
	return line
}

// Awake, the proxy passes bytes both ways; asleep, it accepts a connection
// and holds what it sends, passing nothing on, until it wakes, when it
// passes on what was held first, in order.
func TestTheProxyHoldsNewConnectionsWhileItSleeps(t *testing.T) {
	target := echo(t)
	p := testdb.NewProxy(t, target)

	awake := dial(t, p.URL(target))
	_, err := awake.Write([]byte("one\n"))
	require.NoError(t, err)
	assert.Equal(t, "one\n", readLine(t, bufio.NewReader(awake)))

	p.Sleep()
	held := dial(t, p.URL(target))
	_, err = held.Write([]byte("two\nthree\n"))
	require.NoError(t, err)
	p.WaitFor(t, hang, "one held", func(s testdb.ProxyStats) bool { return s.Held == 1 })
	assert.Equal(t, testdb.ProxyStats{Accepted: 2, Held: 1, Open: 2, Passed: 1}, p.Stats())
	_, err = awake.Write([]byte("four\n"))
	require.NoError(t, err)
	assert.Equal(t, "four\n", readLine(t, bufio.NewReader(awake)), "a connection made before the sleep is not held")

	p.Wake()
	r := bufio.NewReader(held)
	assert.Equal(t, "two\n", readLine(t, r))
	assert.Equal(t, "three\n", readLine(t, r))
	assert.Equal(t, testdb.ProxyStats{Accepted: 2, Held: 0, Open: 2, Passed: 2}, p.Stats())
}

// A client that gives up while held is seen to go; Close closes every
// connection.
func TestTheProxyCountsAClientThatLeavesAndClosesTheRest(t *testing.T) {
	target := echo(t)
	p := testdb.NewProxy(t, target)
	p.Sleep()
	leaving := dial(t, p.URL(target))
	staying := dial(t, p.URL(target))
	p.WaitFor(t, hang, "two held", func(s testdb.ProxyStats) bool { return s.Held == 2 })
	require.NoError(t, leaving.Close())
	p.WaitFor(t, hang, "one gone", func(s testdb.ProxyStats) bool { return s.Open == 1 && s.Held == 1 })

	p.Close()
	_, err := staying.Read(make([]byte, 1))
	assert.Error(t, err, "the connection was closed")
	p.WaitFor(t, hang, "none open", func(s testdb.ProxyStats) bool { return s.Open == 0 })
	assert.Zero(t, p.Stats().Passed)
}

// SleepFor wakes by itself, a while after the first connection it holds.
func TestTheProxyWakesItselfAfterSleepFor(t *testing.T) {
	target := echo(t)
	p := testdb.NewProxy(t, target)
	p.SleepFor(10 * time.Millisecond)
	c := dial(t, p.URL(target))
	_, err := c.Write([]byte("late\n"))
	require.NoError(t, err)
	assert.Equal(t, "late\n", readLine(t, bufio.NewReader(c)))
	assert.Equal(t, 1, p.Stats().Passed)
}
