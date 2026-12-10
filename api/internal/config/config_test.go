package config_test

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/config"
)

// Secret values carry a marker so a test can tell whether one leaked.
const (
	dbSecret     = "SECRET-DB-PASSWORD"
	clientSecret = "SECRET-CLIENT"
)

const (
	user1 = "6f1c2a8e-2b0c-4a51-9b7e-1f6f0d1d4a10"
	user2 = "0b7e2f44-91c1-4b8a-8a51-3c2d9e6f7a20"
)

// complete is an environment that sets every variable.
func complete() map[string]string {
	return map[string]string{
		"DATABASE_URL":       "postgres://gray_app:" + dbSecret + "@db.example:5432/gray?sslmode=require",
		"IDP_BASE_URL":       "http://identity.internal:8080",
		"IDP_PUBLIC_URL":     "https://id.example.com",
		"IDP_AUDIENCE":       "ethanswan:gray",
		"IDP_CLIENT_ID":      "gray-web",
		"IDP_CLIENT_SECRET":  clientSecret,
		"APP_BASE_URL":       "https://gray.example.com",
		"API_RESOURCE_URL":   "https://gray.example.com/api",
		"MCP_RESOURCE_URL":   "https://gray.example.com/mcp",
		"OWNER_USER_IDS":     user1 + "," + user2,
		"ENV":                "prod",
		"LOG_LEVEL":          "debug",
		"PORT":               "8080",
		"HOST":               "127.0.0.1",
		"WEB_DIST":           "/srv/web",
		"SENTRY_DSN":         sentryDSN(),
		"CLI_CLIENT_ID":      "gray-cli",
		"DATABASE_MAX_CONNS": "20",
	}
}

// sentryKey is a DSN's key, made at run time: a literal one would trip the
// repository's secret scan. It carries the marker too.
var sentryKey = func() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "SECRET-SENTRY-" + hex.EncodeToString(b)
}()

// sentryDSN is a DSN holding sentryKey.
func sentryDSN() string { return "https://" + sentryKey + "@sentry.example/1" }

// required is an environment that sets only the required variables.
func required() map[string]string {
	full := complete()
	env := map[string]string{}
	for _, name := range []string{"DATABASE_URL", "IDP_BASE_URL", "IDP_PUBLIC_URL", "IDP_AUDIENCE", "APP_BASE_URL"} {
		env[name] = full[name]
	}
	return env
}

func getenv(env map[string]string) func(string) string {
	return func(name string) string { return env[name] }
}

func with(env map[string]string, name, value string) map[string]string {
	out := map[string]string{}
	for k, v := range env {
		out[k] = v
	}
	out[name] = value
	return out
}

func without(env map[string]string, names ...string) map[string]string {
	out := with(env, "", "")
	delete(out, "")
	for _, name := range names {
		delete(out, name)
	}
	return out
}

func TestLoadCompleteEnvironment(t *testing.T) {
	cfg, err := config.Load(getenv(complete()))
	require.NoError(t, err)
	assert.Equal(t, config.Config{
		DatabaseURL:      "postgres://gray_app:" + dbSecret + "@db.example:5432/gray?sslmode=require",
		IDPBaseURL:       "http://identity.internal:8080",
		IDPPublicURL:     "https://id.example.com",
		IDPAudience:      "ethanswan:gray",
		IDPClientID:      "gray-web",
		IDPClientSecret:  clientSecret,
		AppBaseURL:       "https://gray.example.com",
		APIResourceURL:   "https://gray.example.com/api",
		MCPResourceURL:   "https://gray.example.com/mcp",
		OwnerUserIDs:     []uuid.UUID{uuid.MustParse(user1), uuid.MustParse(user2)},
		Env:              "prod",
		LogLevel:         "debug",
		Host:             "127.0.0.1",
		WebDist:          "/srv/web",
		SentryDSN:        sentryDSN(),
		CLIClientID:      "gray-cli",
		DatabaseMaxConns: 20,
		Port:             8080,
		Production:       true,
	}, cfg)
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := config.Load(getenv(required()))
	require.NoError(t, err)
	assert.Equal(t, "local", cfg.Env)
	assert.Equal(t, "info", cfg.LogLevel)
	assert.Equal(t, 3000, cfg.Port)
	assert.Equal(t, "", cfg.Host, "the default is every interface")
	assert.Equal(t, "./web/dist", cfg.WebDist)
	assert.False(t, cfg.Production)
	assert.Empty(t, cfg.OwnerUserIDs)
	assert.Empty(t, cfg.IDPClientID)
	assert.Empty(t, cfg.IDPClientSecret)
	assert.Empty(t, cfg.APIResourceURL)
	assert.Empty(t, cfg.MCPResourceURL)
	assert.Empty(t, cfg.CLIClientID)
	assert.Equal(t, 12, cfg.DatabaseMaxConns)
	assert.Equal(t, config.DefaultDatabaseMaxConns, cfg.DatabaseMaxConns)
	assert.Empty(t, cfg.SentryDSN)
	assert.Empty(t, cfg.SentryDSNFile)
}

// SENTRY_DSN and SENTRY_DSN_FILE are two ways to give one value: either,
// or neither, but not both. Whether the DSN parses is internal/report's
// question, and a bad one turns reporting off rather than stopping the
// server, so Load takes any value.
func TestLoadSentryDSN(t *testing.T) {
	cfg, err := config.Load(getenv(with(without(complete(), "SENTRY_DSN"), "SENTRY_DSN_FILE", " /mnt/secrets/SENTRY_DSN ")))
	require.NoError(t, err)
	assert.Equal(t, "/mnt/secrets/SENTRY_DSN", cfg.SentryDSNFile)
	assert.Empty(t, cfg.SentryDSN)

	cfg, err = config.Load(getenv(with(complete(), "SENTRY_DSN", "not a dsn "+sentryKey)))
	require.NoError(t, err)
	assert.Equal(t, "not a dsn "+sentryKey, cfg.SentryDSN)

	_, err = config.Load(getenv(with(complete(), "SENTRY_DSN_FILE", "/mnt/secrets/SENTRY_DSN")))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "set SENTRY_DSN or SENTRY_DSN_FILE, not both")
	assert.NotContains(t, err.Error(), sentryKey)
}

// DATABASE_MAX_CONNS is the pool's size. It must leave room beside the
// filters that may run at once (four) for every other request: at least
// eight. The value is not secret, so it is quoted.
func TestLoadDatabaseMaxConns(t *testing.T) {
	assert.Equal(t, 8, config.MinDatabaseMaxConns)
	for _, c := range []struct {
		value string
		want  int
		ok    bool
	}{
		{"", 12, true},
		{"8", 8, true},
		{" 30 ", 30, true},
		{"1000", 1000, true},
		{"7", 0, false},
		{"0", 0, false},
		{"-1", 0, false},
		{"1001", 0, false},
		{"abc", 0, false},
		{"8.5", 0, false},
		{"99999999999999999999", 0, false},
	} {
		t.Run(fmt.Sprintf("%q", c.value), func(t *testing.T) {
			cfg, err := config.Load(getenv(with(complete(), "DATABASE_MAX_CONNS", c.value)))
			if !c.ok {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "DATABASE_MAX_CONNS")
				assert.Contains(t, err.Error(), fmt.Sprintf("%q", strings.TrimSpace(c.value)))
				assert.Contains(t, err.Error(), "from 8 to 1000")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.want, cfg.DatabaseMaxConns)
		})
	}
}

func TestLoadNamesEachMissingRequiredVariable(t *testing.T) {
	for _, name := range []string{"DATABASE_URL", "IDP_BASE_URL", "IDP_PUBLIC_URL", "IDP_AUDIENCE", "APP_BASE_URL"} {
		for _, value := range []string{"", " \t "} {
			t.Run(fmt.Sprintf("%s=%q", name, value), func(t *testing.T) {
				env := with(complete(), name, value)
				if value == "" {
					env = without(complete(), name)
				}
				_, err := config.Load(getenv(env))
				require.Error(t, err)
				assert.Contains(t, err.Error(), name+" is required")
			})
		}
	}
}

func TestLoadNamesEveryProblemInOneError(t *testing.T) {
	env := with(without(complete(), "DATABASE_URL", "IDP_AUDIENCE"), "PORT", "abc")
	_, err := config.Load(getenv(env))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "DATABASE_URL is required")
	assert.Contains(t, err.Error(), "IDP_AUDIENCE is required")
	assert.Contains(t, err.Error(), "PORT")
}

func TestLoadPort(t *testing.T) {
	for _, c := range []struct {
		value string
		want  int
		ok    bool
	}{
		{"", 3000, true},
		{"1", 1, true},
		{" 8080 ", 8080, true},
		{"65535", 65535, true},
		{"abc", 0, false},
		{"0", 0, false},
		{"65536", 0, false},
		{"-1", 0, false},
		{"80.5", 0, false},
	} {
		t.Run(fmt.Sprintf("%q", c.value), func(t *testing.T) {
			cfg, err := config.Load(getenv(with(complete(), "PORT", c.value)))
			if !c.ok {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "PORT")
				assert.Contains(t, err.Error(), fmt.Sprintf("%q", strings.TrimSpace(c.value)),
					"PORT is not secret, so its value helps the operator")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.want, cfg.Port)
		})
	}
}

func TestLoadOwnerUserIDs(t *testing.T) {
	id1, id2 := uuid.MustParse(user1), uuid.MustParse(user2)
	for _, c := range []struct {
		value string
		want  []uuid.UUID
	}{
		{"", []uuid.UUID{}},
		{"   ", []uuid.UUID{}},
		{user1, []uuid.UUID{id1}},
		{user1 + "," + user2, []uuid.UUID{id1, id2}},
		{" " + user1 + " ,  " + user2 + " ", []uuid.UUID{id1, id2}},
		{strings.ToUpper(user1), []uuid.UUID{id1}},
		// Duplicates are dropped, keeping the first of each.
		{user1 + "," + user2 + "," + user1, []uuid.UUID{id1, id2}},
		{user2 + "," + strings.ToUpper(user2) + "," + user1, []uuid.UUID{id2, id1}},
	} {
		t.Run(fmt.Sprintf("%q", c.value), func(t *testing.T) {
			cfg, err := config.Load(getenv(with(with(complete(), "ENV", "staging"), "OWNER_USER_IDS", c.value)))
			require.NoError(t, err)
			assert.Equal(t, c.want, cfg.OwnerUserIDs)
		})
	}
}

func TestLoadRefusesMalformedOwnerUserID(t *testing.T) {
	for _, c := range []struct {
		value string
		entry string
	}{
		{"a, b", "entry 1"},
		{user1 + ", not-a-uuid", "entry 2"},
		{user1 + ",," + user2, "entry 2"},
		{user1 + ",", "entry 2"},
		// Forms uuid.Parse accepts but an identity subject never takes.
		{"urn:uuid:" + user1, "entry 1"},
		{"{" + user1 + "}", "entry 1"},
		{strings.ReplaceAll(user1, "-", ""), "entry 1"},
	} {
		t.Run(fmt.Sprintf("%q", c.value), func(t *testing.T) {
			_, err := config.Load(getenv(with(complete(), "OWNER_USER_IDS", c.value)))
			require.Error(t, err)
			assert.Contains(t, err.Error(), "OWNER_USER_IDS "+c.entry+" ")
			assert.Contains(t, err.Error(), "not a UUID")
		})
	}
}

func TestLoadRefusesTheNilUUIDInOwnerUserIDs(t *testing.T) {
	_, err := config.Load(getenv(with(complete(), "OWNER_USER_IDS", user1+", "+uuid.Nil.String())))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "OWNER_USER_IDS entry 2 is the nil UUID")
}

func TestSignInOpen(t *testing.T) {
	cfg, err := config.Load(getenv(with(with(complete(), "ENV", "staging"), "OWNER_USER_IDS", " ")))
	require.NoError(t, err)
	assert.True(t, cfg.SignInOpen())
	cfg, err = config.Load(getenv(with(complete(), "OWNER_USER_IDS", user1)))
	require.NoError(t, err)
	assert.False(t, cfg.SignInOpen())
}

// Production never lets anyone in: it refuses to start without an owner,
// whatever else says so, since an empty list opens Gray to every identity
// account.
func TestProductionNeedsAnOwner(t *testing.T) {
	for _, env := range []string{"prod", "production", "PROD"} {
		for _, value := range []string{"", "  "} {
			_, err := config.Load(getenv(with(with(complete(), "ENV", env), "OWNER_USER_IDS", value)))
			require.Error(t, err, "%s %q", env, value)
			assert.Contains(t, err.Error(), "OWNER_USER_IDS is required when ENV is prod or production")
		}
		_, err := config.Load(getenv(without(with(complete(), "ENV", env), "OWNER_USER_IDS")))
		require.Error(t, err, env)
	}
	for _, env := range []string{"staging", "local", "test"} {
		cfg, err := config.Load(getenv(with(with(complete(), "ENV", env), "OWNER_USER_IDS", "")))
		require.NoError(t, err, env)
		assert.True(t, cfg.SignInOpen())
	}
}

// ALLOWED_USER_IDS, the name the owners' ids had, grants nothing: it may
// only repeat OWNER_USER_IDS, for the release before, which reads it.
func TestTheRetiredAllowlist(t *testing.T) {
	staging := with(complete(), "ENV", "staging")
	for _, c := range []struct {
		owners, retired string
		ok              bool
	}{
		{user1, "", true},
		{user1, user1, true},
		{user1 + "," + user2, " " + strings.ToUpper(user2) + ", " + user1, true},
		{user1, user1 + "," + user1, true},
		{user1, user2, false},
		{user1, user1 + "," + user2, false},
		{user1 + "," + user2, user1, false},
		{"", user1, false},
		{user1, "not-a-uuid", false},
	} {
		cfg, err := config.Load(getenv(with(with(staging, "OWNER_USER_IDS", c.owners), "ALLOWED_USER_IDS", c.retired)))
		if !c.ok {
			require.Error(t, err, "%q %q", c.owners, c.retired)
			assert.Contains(t, err.Error(), "ALLOWED_USER_IDS")
			assert.NotContains(t, err.Error(), user2)
			continue
		}
		require.NoError(t, err, "%q %q", c.owners, c.retired)
		owners, _ := config.Load(getenv(with(staging, "OWNER_USER_IDS", c.owners)))
		assert.Equal(t, owners.OwnerUserIDs, cfg.OwnerUserIDs, "the retired name adds nobody")
	}
}

// urlVariables are the URL variables a malformed value of which stops the
// server starting. MCP_RESOURCE_URL's turns MCP off instead
// (TestAMalformedMCPResourceURLTurnsMCPOff).
var urlVariables = []string{"IDP_BASE_URL", "IDP_PUBLIC_URL", "APP_BASE_URL", "API_RESOURCE_URL"}

// No URL may carry a user name or password, and the error never quotes it.
func TestLoadRefusesUserInfoInURLs(t *testing.T) {
	for _, name := range urlVariables {
		for _, value := range []string{
			"https://user:LEAKED-PW@host.example",
			"https://LEAKED-USER@host.example",
			"https://:LEAKED-PW@host.example",
		} {
			t.Run(name+"="+value, func(t *testing.T) {
				_, err := config.Load(getenv(with(complete(), name, value)))
				require.Error(t, err)
				assert.Contains(t, err.Error(), name+" must not contain a user name or password")
				assert.NotContains(t, err.Error(), "LEAKED")
			})
		}
	}
}

func TestLoadRefusesBadURLPorts(t *testing.T) {
	for _, name := range urlVariables {
		for _, value := range []string{
			"https://host.example:",
			"https://host.example:0",
			"https://host.example:65536",
			"https://host.example:99999",
			"https://[::1]:",
		} {
			t.Run(name+"="+value, func(t *testing.T) {
				_, err := config.Load(getenv(with(complete(), name, value)))
				require.Error(t, err)
				assert.Contains(t, err.Error(), name+" must have a port from 1 to 65535, or none")
			})
		}
	}
	cfg, err := config.Load(getenv(with(complete(), "IDP_BASE_URL", "http://identity.internal:65535")))
	require.NoError(t, err)
	assert.Equal(t, "http://identity.internal:65535", cfg.IDPBaseURL)
}

// APP_BASE_URL and IDP_PUBLIC_URL are compared exactly with a browser's
// Origin and a token's iss, so they are normalised: scheme and host in
// lower case, no default port, no trailing slash.
func TestLoadNormalisesOriginAndIssuer(t *testing.T) {
	for _, c := range []struct{ name, value, want string }{
		{"APP_BASE_URL", "HTTPS://Gray.Example.COM:443/", "https://gray.example.com"},
		{"APP_BASE_URL", "http://LOCALHOST:80", "http://localhost"},
		{"APP_BASE_URL", "http://localhost:3000/", "http://localhost:3000"},
		{"APP_BASE_URL", "https://[::1]:443", "https://[::1]"},
		{"APP_BASE_URL", "https://[::1]:8443", "https://[::1]:8443"},
		{"IDP_PUBLIC_URL", "HTTPS://ID.Example.com:443/", "https://id.example.com"},
		{"IDP_PUBLIC_URL", "https://id.example.com", "https://id.example.com"},
		{"IDP_PUBLIC_URL", "http://id.example.com:80/realms/Gray/", "http://id.example.com/realms/Gray"},
		{"IDP_PUBLIC_URL", "https://id.example.com:8443/x", "https://id.example.com:8443/x"},
	} {
		t.Run(c.name+"="+c.value, func(t *testing.T) {
			cfg, err := config.Load(getenv(with(complete(), c.name, c.value)))
			require.NoError(t, err)
			got := cfg.AppBaseURL
			if c.name == "IDP_PUBLIC_URL" {
				got = cfg.IDPPublicURL
			}
			assert.Equal(t, c.want, got)
		})
	}

	// An issuer has no query or fragment.
	for _, value := range []string{"https://id.example.com?x=1", "https://id.example.com/#f", "https://id.example.com?"} {
		_, err := config.Load(getenv(with(complete(), "IDP_PUBLIC_URL", value)))
		require.Error(t, err, value)
		assert.Contains(t, err.Error(), "IDP_PUBLIC_URL must have no query or fragment")
	}
}

func TestLoadURLs(t *testing.T) {
	bad := []string{
		"not a url",
		"identity.example.com",
		"/relative/path",
		"ftp://identity.example.com",
		"https://",
		"https:opaque",
		"https://host:notaport",
	}
	for _, name := range urlVariables {
		for _, value := range bad {
			t.Run(name+"="+value, func(t *testing.T) {
				_, err := config.Load(getenv(with(complete(), name, value)))
				require.Error(t, err)
				assert.Contains(t, err.Error(), name+" must be an absolute http or https URL")
			})
		}
	}

	// APP_BASE_URL is an origin: nothing after the host and port.
	for _, value := range []string{
		"https://gray.example.com/app",
		"https://gray.example.com?x=1",
		"https://gray.example.com#top",
		"https://gray.example.com#",
		"https://gray.example.com?",
	} {
		t.Run("APP_BASE_URL="+value, func(t *testing.T) {
			_, err := config.Load(getenv(with(complete(), "APP_BASE_URL", value)))
			require.Error(t, err)
			assert.Contains(t, err.Error(), "APP_BASE_URL must be an origin")
		})
	}

	// Paths are fine on the other three; a trailing slash on APP_BASE_URL is
	// dropped, so callers can append paths to it.
	env := complete()
	env["IDP_BASE_URL"] = "http://identity.internal:8080/prefix"
	env["APP_BASE_URL"] = "http://localhost:3000/"
	cfg, err := config.Load(getenv(env))
	require.NoError(t, err)
	assert.Equal(t, "http://identity.internal:8080/prefix", cfg.IDPBaseURL)
	assert.Equal(t, "http://localhost:3000", cfg.AppBaseURL)

	// API_RESOURCE_URL is optional.
	cfg, err = config.Load(getenv(without(complete(), "API_RESOURCE_URL")))
	require.NoError(t, err)
	assert.Empty(t, cfg.APIResourceURL)
}

func TestLoadProduction(t *testing.T) {
	for value, want := range map[string]bool{
		"":           false,
		"local":      false,
		"staging":    false,
		"prod":       true,
		"production": true,
		"PRODUCTION": true,
		"Prod":       true,
	} {
		t.Run(fmt.Sprintf("%q", value), func(t *testing.T) {
			cfg, err := config.Load(getenv(with(complete(), "ENV", value)))
			require.NoError(t, err)
			assert.Equal(t, want, cfg.Production)
		})
	}
}

func TestLoadLogLevel(t *testing.T) {
	for value, want := range map[string]string{
		"":      "info",
		"debug": "debug",
		"INFO":  "info",
		"Warn":  "warn",
		"error": "error",
	} {
		t.Run(fmt.Sprintf("%q", value), func(t *testing.T) {
			cfg, err := config.Load(getenv(with(complete(), "LOG_LEVEL", value)))
			require.NoError(t, err)
			assert.Equal(t, want, cfg.LogLevel)
		})
	}

	_, err := config.Load(getenv(with(complete(), "LOG_LEVEL", "verbose")))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `LOG_LEVEL "verbose"`)
}

func TestSlogLevel(t *testing.T) {
	for value, want := range map[string]slog.Level{
		"debug": slog.LevelDebug,
		"info":  slog.LevelInfo,
		"warn":  slog.LevelWarn,
		"error": slog.LevelError,
	} {
		cfg, err := config.Load(getenv(with(complete(), "LOG_LEVEL", value)))
		require.NoError(t, err)
		assert.Equal(t, want, cfg.SlogLevel(), value)
	}
}

// No error message quotes the value of any variable except the three that
// are never secret: PORT, ENV and LOG_LEVEL.
func TestLoadErrorsQuoteNoOtherValue(t *testing.T) {
	const marker = "LEAKED"
	env := map[string]string{
		"DATABASE_URL":      "",
		"IDP_BASE_URL":      "ftp://" + marker + "-idp-base",
		"IDP_PUBLIC_URL":    marker + "-idp-public",
		"IDP_AUDIENCE":      " ",
		"IDP_CLIENT_ID":     marker + "-client-id",
		"IDP_CLIENT_SECRET": marker + "-client-secret",
		"APP_BASE_URL":      "https://" + marker + ".example/path",
		"API_RESOURCE_URL":  "https://user:" + marker + "@",
		"MCP_RESOURCE_URL":  "https://" + marker + ".example/elsewhere",
		"OWNER_USER_IDS":    marker + "@example.com",
		"HOST":              marker + "-host",
		"WEB_DIST":          marker + "-web",
		"PORT":              "abc",
		"LOG_LEVEL":         "verbose",
		"SENTRY_DSN":        "https://" + marker + "@sentry.example/1",
		"SENTRY_DSN_FILE":   "/" + marker + "-file",
	}
	_, err := config.Load(getenv(env))
	require.Error(t, err)
	assert.NotContains(t, err.Error(), marker)
	for _, name := range []string{"DATABASE_URL", "IDP_BASE_URL", "IDP_PUBLIC_URL", "IDP_AUDIENCE",
		"APP_BASE_URL", "API_RESOURCE_URL", "OWNER_USER_IDS", "PORT", "LOG_LEVEL"} {
		assert.Contains(t, err.Error(), name)
	}

	// A DATABASE_URL is never quoted, even one that is merely present.
	_, err = config.Load(getenv(with(without(complete(), "IDP_AUDIENCE"), "DATABASE_URL", "x"+dbSecret)))
	require.Error(t, err)
	assert.NotContains(t, err.Error(), dbSecret)
}

// Printing or logging a Config by accident must not reveal a secret, by any
// fmt verb, slog handler or JSON encoding.
func TestConfigFormattingRedactsSecrets(t *testing.T) {
	cfg, err := config.Load(getenv(complete()))
	require.NoError(t, err)

	var outputs []string
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%d", "%x", "%T %v"} {
		outputs = append(outputs, fmt.Sprintf(verb, cfg))
		outputs = append(outputs, fmt.Sprintf(verb, &cfg))
	}
	outputs = append(outputs, fmt.Sprint(cfg), fmt.Sprintln(cfg), cfg.String())

	var text, js bytes.Buffer
	slog.New(slog.NewTextHandler(&text, nil)).Info("config", "config", cfg, "ptr", &cfg)
	slog.New(slog.NewJSONHandler(&js, nil)).Info("config", "config", cfg, "ptr", &cfg)
	outputs = append(outputs, text.String(), js.String())

	marshalled, err := json.Marshal(cfg)
	require.NoError(t, err)
	outputs = append(outputs, string(marshalled))
	marshalled, err = json.Marshal(struct{ Inner *config.Config }{&cfg})
	require.NoError(t, err)
	outputs = append(outputs, string(marshalled))

	for _, out := range outputs {
		for _, secret := range []string{dbSecret, clientSecret, sentryKey} {
			assert.NotContains(t, out, secret, "in %q", out)
		}
	}

	// What is not secret still shows, so a logged Config is useful.
	assert.Contains(t, fmt.Sprintf("%+v", cfg), "https://id.example.com")
	assert.Contains(t, fmt.Sprintf("%+v", cfg), "[redacted]")
	assert.Contains(t, js.String(), "https://gray.example.com")
	assert.Contains(t, js.String(), "[redacted]")
	assert.Contains(t, js.String(), `"cli_client_id":"gray-cli"`)
	assert.Contains(t, js.String(), `"database_max_conns":20`)
	assert.Contains(t, js.String(), `"mcp_resource_url":"https://gray.example.com/mcp"`)
	assert.Contains(t, fmt.Sprintf("%+v", cfg), `MCPResourceURL:"https://gray.example.com/mcp"`)
	assert.Contains(t, fmt.Sprintf("%+v", cfg), `CLIClientID:"gray-cli"`)
	assert.Contains(t, fmt.Sprintf("%+v", cfg), "DatabaseMaxConns:20")
	assert.Contains(t, string(marshalled), "ethanswan:gray")
}

// An unset secret shows as empty, not as redacted, so a log line tells the
// operator whether it was set.
func TestConfigFormattingShowsUnsetSecretsAsEmpty(t *testing.T) {
	cfg, err := config.Load(getenv(required()))
	require.NoError(t, err)
	out := cfg.String()
	assert.Contains(t, out, `IDPClientSecret:""`)
	assert.Contains(t, out, `DatabaseURL:[redacted]`)
}

// MCP_RESOURCE_URL is the MCP server's resource: an http or https URL whose
// path is exactly /mcp, normalised as APP_BASE_URL is, so that it can be
// compared with APP_BASE_URL followed by /mcp, and with a token's aud,
// exactly. A value of any other shape turns MCP off, and the reason names
// the variable and never quotes its value.
func TestLoadMCPResourceURL(t *testing.T) {
	for _, c := range []struct{ value, want string }{
		{"https://gray.example.com/mcp", "https://gray.example.com/mcp"},
		{"  https://gray.example.com/mcp \t", "https://gray.example.com/mcp"},
		{"HTTPS://Gray.Example.COM:443/mcp", "https://gray.example.com/mcp"},
		{"http://localhost:3000/mcp", "http://localhost:3000/mcp"},
	} {
		t.Run(c.value, func(t *testing.T) {
			cfg, err := config.Load(getenv(with(complete(), "MCP_RESOURCE_URL", c.value)))
			require.NoError(t, err)
			assert.Equal(t, c.want, cfg.MCPResourceURL)
		})
	}
	for _, value := range []string{
		"https://gray.example.com",
		"https://gray.example.com/",
		"https://gray.example.com/mcp/",
		"https://gray.example.com/MCP",
		"https://gray.example.com/api",
		"https://gray.example.com/mcp/x",
		"https://gray.example.com/x/mcp",
		"https://gray.example.com/m%63p",
		"https://gray.example.com/mcp?x=1",
		"https://gray.example.com/mcp?",
		"https://gray.example.com/mcp#top",
		"https://gray.example.com/mcp#",
	} {
		t.Run(value, func(t *testing.T) {
			mcpIsOff(t, value, "MCP_RESOURCE_URL must be an http or https URL whose path is exactly /mcp, "+
				"with no query or fragment")
		})
	}
}

// A malformed MCP_RESOURCE_URL, of any kind, turns MCP off rather than
// stopping the server, which then says why at start-up: the reason names
// the variable and what is wrong, never the value, which could hold a
// password; nor does the configuration, printed or logged, hold it.
func TestAMalformedMCPResourceURLTurnsMCPOff(t *testing.T) {
	for value, reason := range map[string]string{
		"ftp://LEAKED.example/mcp": "MCP_RESOURCE_URL must be an absolute http or https URL with a host",
		"/mcp":                     "MCP_RESOURCE_URL must be an absolute http or https URL with a host",
		"https://user:LEAKED@gray.example.com/mcp": "MCP_RESOURCE_URL must not contain a user name or password",
		"https://LEAKED@gray.example.com/mcp":      "MCP_RESOURCE_URL must not contain a user name or password",
		"https://LEAKED.example:99999/mcp":         "MCP_RESOURCE_URL must have a port from 1 to 65535, or none",
		"https://LEAKED.example/elsewhere": "MCP_RESOURCE_URL must be an http or https URL whose path is exactly /mcp, " +
			"with no query or fragment",
	} {
		t.Run(value, func(t *testing.T) { mcpIsOff(t, value, reason) })
	}
}

func mcpIsOff(t *testing.T, value, reason string) {
	t.Helper()
	cfg, err := config.Load(getenv(with(complete(), "MCP_RESOURCE_URL", value)))
	require.NoError(t, err, "the server starts")
	resource, on := cfg.MCPResource()
	assert.False(t, on)
	assert.Empty(t, resource)
	assert.Empty(t, cfg.MCPResourceURL, "the value is not kept")
	assert.Equal(t, reason, cfg.MCPOffReason())
	var logged bytes.Buffer
	slog.New(slog.NewTextHandler(&logged, nil)).Info("config", "config", cfg)
	for _, out := range []string{cfg.MCPOffReason(), fmt.Sprintf("%v %+v %#v %s", cfg, cfg, cfg, cfg), logged.String()} {
		assert.NotContains(t, out, "LEAKED")
		assert.NotContains(t, out, "gray.example.com/mcp/")
	}
}

// MCP is served only when MCP_RESOURCE_URL is APP_BASE_URL followed by
// /mcp. Unset, it is off; set on another origin, as a bifrost preview's is
// (it inherits staging's ConfigMap and gets its own APP_BASE_URL), it is
// off too, and the server says why at start-up.
func TestMCPResource(t *testing.T) {
	cfg, err := config.Load(getenv(complete()))
	require.NoError(t, err)
	resource, on := cfg.MCPResource()
	assert.True(t, on)
	assert.Equal(t, "https://gray.example.com/mcp", resource)
	assert.Empty(t, cfg.MCPOffReason())

	// Normalised alike, so written differently they still agree.
	cfg, err = config.Load(getenv(with(with(complete(), "APP_BASE_URL", "HTTPS://GRAY.example.com:443/"),
		"MCP_RESOURCE_URL", "https://gray.EXAMPLE.com/mcp")))
	require.NoError(t, err)
	resource, on = cfg.MCPResource()
	assert.True(t, on)
	assert.Equal(t, "https://gray.example.com/mcp", resource)

	cfg, err = config.Load(getenv(without(complete(), "MCP_RESOURCE_URL")))
	require.NoError(t, err)
	resource, on = cfg.MCPResource()
	assert.False(t, on)
	assert.Empty(t, resource)
	assert.Equal(t, "MCP_RESOURCE_URL is not set", cfg.MCPOffReason())

	for _, appBase := range []string{"https://pr-12.preview.example.com", "http://gray.example.com",
		"https://gray.example.com:8443"} {
		cfg, err = config.Load(getenv(with(complete(), "APP_BASE_URL", appBase)))
		require.NoError(t, err, appBase)
		resource, on = cfg.MCPResource()
		assert.False(t, on, appBase)
		assert.Empty(t, resource, appBase)
		assert.Equal(t, "MCP_RESOURCE_URL is not on APP_BASE_URL's origin", cfg.MCPOffReason(), appBase)
		assert.Equal(t, "https://gray.example.com/mcp", cfg.MCPResourceURL, "the value is kept, for the log line")
	}
}
