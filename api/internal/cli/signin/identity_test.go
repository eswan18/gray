package signin_test

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/wire"
)

func ptr(s string) *string { return &s }

func mustServer(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := prefs.ParseServer(raw)
	require.NoError(t, err)
	return u
}

func TestCheckPublicConfig(t *testing.T) {
	good := func(server, idp, resource string) (string, wire.PublicConfig) {
		return server, wire.PublicConfig{Environment: "test", IDPPublicURL: idp, CLIClientID: ptr("gray-cli"), APIResourceURL: ptr(resource)}
	}
	t.Run("ok", func(t *testing.T) {
		server, pc := good("https://app.test", "https://id.test", "https://app.test/api")
		id, err := signin.CheckPublicConfig(mustServer(t, server), pc)
		require.NoError(t, err)
		assert.Equal(t, "https://id.test", id.PublicURL.String())
		assert.Equal(t, "https://id.test", id.Issuer)
		assert.Equal(t, "gray-cli", id.ClientID)
		assert.Equal(t, "https://app.test/api", id.Resource)
		assert.Equal(t, "https://id.test/oauth/authorize", id.AuthorizeEndpoint())
		assert.Equal(t, "https://id.test/oauth/token", id.TokenEndpoint())
	})
	t.Run("identity under a path", func(t *testing.T) {
		server, pc := good("https://app.test", "https://id.test/idp", "https://app.test/api")
		id, err := signin.CheckPublicConfig(mustServer(t, server), pc)
		require.NoError(t, err)
		assert.Equal(t, "https://id.test/idp/oauth/token", id.TokenEndpoint())
		assert.Equal(t, "https://id.test/idp", id.Issuer)
	})
	t.Run("loopback identity with a loopback server", func(t *testing.T) {
		server, pc := good("http://127.0.0.1:8", "http://127.0.0.1:9", "http://127.0.0.1:8/api")
		id, err := signin.CheckPublicConfig(mustServer(t, server), pc)
		require.NoError(t, err)
		assert.Equal(t, "http://127.0.0.1:9/oauth/authorize", id.AuthorizeEndpoint())
	})
	t.Run("https identity with a loopback server", func(t *testing.T) {
		server, pc := good("http://localhost:8", "https://id.test", "http://localhost:8/api")
		_, err := signin.CheckPublicConfig(mustServer(t, server), pc)
		require.NoError(t, err)
	})

	refusals := []struct {
		name   string
		server string
		pc     wire.PublicConfig
		want   []string
	}{
		{"identity not https", "https://app.test",
			wire.PublicConfig{IDPPublicURL: "http://id.test", CLIClientID: ptr("gray-cli"), APIResourceURL: ptr("https://app.test/api")},
			[]string{"http://id.test", "https"}},
		{"loopback identity with a server that is not", "https://app.test",
			wire.PublicConfig{IDPPublicURL: "http://127.0.0.1:9", CLIClientID: ptr("gray-cli"), APIResourceURL: ptr("https://app.test/api")},
			[]string{"http://127.0.0.1:9", "https"}},
		{"identity on a mapped address", "http://127.0.0.1:8",
			wire.PublicConfig{IDPPublicURL: "http://[::ffff:127.0.0.1]:9", CLIClientID: ptr("gray-cli"), APIResourceURL: ptr("http://127.0.0.1:8/api")},
			[]string{"https"}},
		{"no client id", "https://app.test",
			wire.PublicConfig{IDPPublicURL: "https://id.test", APIResourceURL: ptr("https://app.test/api")},
			[]string{"this server is not set up for the command-line client (CLI_CLIENT_ID is empty)"}},
		{"an empty client id", "https://app.test",
			wire.PublicConfig{IDPPublicURL: "https://id.test", CLIClientID: ptr(""), APIResourceURL: ptr("https://app.test/api")},
			[]string{"CLI_CLIENT_ID is empty"}},
		{"a client id with a control character", "https://app.test",
			wire.PublicConfig{IDPPublicURL: "https://id.test", CLIClientID: ptr("gray\x1b[31m"), APIResourceURL: ptr("https://app.test/api")},
			[]string{"client id"}},
		{"no resource", "https://app.test",
			wire.PublicConfig{IDPPublicURL: "https://id.test", CLIClientID: ptr("gray-cli")},
			[]string{"this server does not accept command-line sign-ins (API_RESOURCE_URL is empty)"}},
		{"resource on another host", "https://app.test",
			wire.PublicConfig{IDPPublicURL: "https://id.test", CLIClientID: ptr("gray-cli"), APIResourceURL: ptr("https://other.test/api")},
			[]string{"https://other.test", "https://app.test"}},
		{"resource on another port", "https://app.test",
			wire.PublicConfig{IDPPublicURL: "https://id.test", CLIClientID: ptr("gray-cli"), APIResourceURL: ptr("https://app.test:8443/api")},
			[]string{"https://app.test:8443", "https://app.test"}},
		{"resource on another scheme", "https://app.test",
			wire.PublicConfig{IDPPublicURL: "https://id.test", CLIClientID: ptr("gray-cli"), APIResourceURL: ptr("http://app.test/api")},
			[]string{"http://app.test", "https://app.test"}},
		{"resource with user info", "https://app.test",
			wire.PublicConfig{IDPPublicURL: "https://id.test", CLIClientID: ptr("gray-cli"), APIResourceURL: ptr("https://u@app.test/api")},
			[]string{"resource"}},
		{"identity with a query", "https://app.test",
			wire.PublicConfig{IDPPublicURL: "https://id.test?x=1", CLIClientID: ptr("gray-cli"), APIResourceURL: ptr("https://app.test/api")},
			[]string{"query"}},
		{"identity with user info", "https://app.test",
			wire.PublicConfig{IDPPublicURL: "https://user:pw@id.test", CLIClientID: ptr("gray-cli"), APIResourceURL: ptr("https://app.test/api")},
			[]string{"user name"}},
		{"identity with a fragment", "https://app.test",
			wire.PublicConfig{IDPPublicURL: "https://id.test#f", CLIClientID: ptr("gray-cli"), APIResourceURL: ptr("https://app.test/api")},
			[]string{"fragment"}},
		{"identity not a URL", "https://app.test",
			wire.PublicConfig{IDPPublicURL: "id.test", CLIClientID: ptr("gray-cli"), APIResourceURL: ptr("https://app.test/api")},
			[]string{"identity"}},
		{"identity empty", "https://app.test",
			wire.PublicConfig{IDPPublicURL: "", CLIClientID: ptr("gray-cli"), APIResourceURL: ptr("https://app.test/api")},
			[]string{"identity"}},
		{"identity's host not ASCII", "https://app.test",
			wire.PublicConfig{IDPPublicURL: "https://bücher.de", CLIClientID: ptr("gray-cli"), APIResourceURL: ptr("https://app.test/api")},
			[]string{"ASCII"}},
		{"identity on another scheme", "https://app.test",
			wire.PublicConfig{IDPPublicURL: "ftp://id.test", CLIClientID: ptr("gray-cli"), APIResourceURL: ptr("https://app.test/api")},
			[]string{"https"}},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			_, err := signin.CheckPublicConfig(mustServer(t, tt.server), tt.pc)
			require.Error(t, err)
			for _, w := range tt.want {
				assert.Contains(t, err.Error(), w)
			}
			assert.NotContains(t, err.Error(), "pw@", "no password is repeated")
			assert.NotContains(t, err.Error(), "\x1b", "no control character is repeated")
		})
	}
}
