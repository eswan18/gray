package clitest

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestMain closes the database every test of this binary shares, once
// they have all run.
func TestMain(m *testing.M) {
	code := m.Run()
	closeShared()
	os.Exit(code)
}

// lockedBuffer is a bytes.Buffer safe for writers in other goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// leaks names each secret text holds, whole or as any 12 characters of it.
func leaks(text string, secrets map[string]string) []string {
	var found []string
	for name, v := range secrets {
		if v == "" {
			continue
		}
		if len(v) < 12 {
			if strings.Contains(text, v) {
				found = append(found, name)
			}
			continue
		}
		for i := 0; i+12 <= len(v); i++ {
			if strings.Contains(text, v[i:i+12]) {
				found = append(found, name)
				break
			}
		}
	}
	return found
}

// lastLine is s's last line, with its newline.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	return lines[len(lines)-1] + "\n"
}

func cut(s, sep string) (string, string, bool) { return strings.Cut(s, sep) }

// staticTokens is a client.TokenSource with one token.
type staticTokens string

func (s staticTokens) Token(context.Context) (string, error)         { return string(s), nil }
func (s staticTokens) Renew(context.Context, string) (string, error) { return string(s), nil }

// envelope is the server's error envelope.
type envelope struct {
	Code    string              `json:"code"`
	Message string              `json:"message"`
	Fields  map[string][]string `json:"fields"`
}

func decodeEnvelope(t testing.TB, body []byte) envelope {
	t.Helper()
	var e struct {
		Error envelope `json:"error"`
	}
	require.NoError(t, json.Unmarshal(body, &e), "%s", body)
	return e.Error
}
