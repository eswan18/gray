package testdb_test

import (
	"bufio"
	"net"
	"net/url"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/testdb"
)

// A LateHost refuses every connection until it opens, and then passes each
// on, both ways; Close closes what is open through it.
func TestALateHostRefusesUntilItOpens(t *testing.T) {
	target := echo(t)
	h := testdb.NewLateHost(t, target)
	u, err := url.Parse(h.URL(target))
	require.NoError(t, err)

	for range 2 {
		_, err := net.Dial("tcp", u.Host)
		require.ErrorIs(t, err, syscall.ECONNREFUSED)
	}

	h.Open(t)
	c := dial(t, h.URL(target))
	_, err = c.Write([]byte("one\n"))
	require.NoError(t, err)
	r := bufio.NewReader(c)
	assert.Equal(t, "one\n", readLine(t, r))

	h.Close()
	_, err = r.ReadString('\n')
	assert.Error(t, err, "the connection was closed")
}
