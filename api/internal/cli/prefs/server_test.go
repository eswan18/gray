package prefs_test

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/prefs"
)

func TestParseServer(t *testing.T) {
	accepted := []struct{ raw, want string }{
		{"https://App.GrayTasks.com/", "https://app.graytasks.com"},
		{"https://app.graytasks.com", "https://app.graytasks.com"},
		{"HTTPS://app.graytasks.com", "https://app.graytasks.com"},
		{"https://x.test:443", "https://x.test"},
		{"https://x.test:8443", "https://x.test:8443"},
		{"http://localhost:3000", "http://localhost:3000"},
		{"http://LOCALHOST:3000/", "http://localhost:3000"},
		{"http://127.0.0.1:3000", "http://127.0.0.1:3000"},
		{"http://127.0.0.1:80", "http://127.0.0.1"},
		{"http://127.9.9.9", "http://127.9.9.9"},
		{"http://[::1]:3000", "http://[::1]:3000"},
		{"http://[0:0:0:0:0:0:0:1]:3000", "http://[::1]:3000"},
		{"https://[2001:db8::1]", "https://[2001:db8::1]"},
	}
	for _, tt := range accepted {
		t.Run("accepts "+tt.raw, func(t *testing.T) {
			u, err := prefs.ParseServer(tt.raw)
			require.NoError(t, err)
			assert.Equal(t, tt.want, u.String())
		})
	}

	refused := []struct {
		raw    string
		reason string // a phrase of the error, which says why
	}{
		{"http://example.com", "loopback"},
		{"http://10.0.0.1:3000", "loopback"},
		{"http://localhost.example.com", "loopback"},
		{"ftp://x", "https"},
		{"https://x/api", "path"},
		{"https://u:p@x", "user name or password"},
		{"https://u@x", "user name or password"},
		{"https://x?y=1", "query"},
		{"https://x?", "query"},
		{"https://x#f", "fragment"},
		{"", "empty"},
		{"app.graytasks.com", "https://"},
		{"https://", "host"},
		{"https:x", "https://"},
		{"https://x.test:0", "port"},
		{"https://x.test:70000", "port"},
		{"https://x.test:abc", "not a valid URL"},
		{" https://x.test", "not a valid URL"},
	}
	for _, tt := range refused {
		t.Run("refuses "+tt.raw, func(t *testing.T) {
			u, err := prefs.ParseServer(tt.raw)
			require.Error(t, err)
			assert.Nil(t, u)
			assert.Contains(t, err.Error(), tt.reason)
			assert.NotContains(t, err.Error(), "u:p", "the error never shows credentials")
		})
	}
}

func TestIsLoopback(t *testing.T) {
	tests := []struct {
		host string
		want bool
	}{
		{"localhost", true},
		{"LocalHost", true},
		{"localhost:3000", true},
		{"127.0.0.1", true},
		{"127.9.9.9:80", true},
		{"[::1]:3000", true},
		{"example.com", false},
		{"localhost.example.com", false},
		{"10.0.0.1", false},
		{"128.0.0.1", false},
		{"[::2]", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			assert.Equal(t, tt.want, prefs.IsLoopback(&url.URL{Scheme: "http", Host: tt.host}))
		})
	}
}

func TestServerKey(t *testing.T) {
	tests := []struct{ raw, want string }{
		{"https://App.GrayTasks.com/", "https://app.graytasks.com"},
		{"https://x.test:443", "https://x.test"},
		{"https://x.test:8443", "https://x.test:8443"},
		{"http://localhost:3000", "http://localhost:3000"},
		{"http://[::1]:3000", "http://[::1]:3000"},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			u, err := prefs.ParseServer(tt.raw)
			require.NoError(t, err)
			assert.Equal(t, tt.want, prefs.ServerKey(u))
		})
	}

	t.Run("normalizes a URL that did not come from ParseServer", func(t *testing.T) {
		u := &url.URL{Scheme: "HTTPS", Host: "X.Test:443", Path: "/"}
		assert.Equal(t, "https://x.test", prefs.ServerKey(u))
		u = &url.URL{Scheme: "http", Host: "LOCALHOST:80"}
		assert.Equal(t, "http://localhost", prefs.ServerKey(u))
	})
}
