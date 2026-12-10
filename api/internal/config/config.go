// Package config reads the server's environment once, at start-up, and
// refuses a bad one with every problem listed together. There is no .env
// loading.
//
// Three values are secret: DATABASE_URL, IDP_CLIENT_SECRET and SENTRY_DSN.
// No error from Load quotes any variable's value except PORT, ENV,
// LOG_LEVEL and DATABASE_MAX_CONNS, which are never secret, and a Config prints, logs and marshals
// with the secrets redacted.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// Config is the validated environment.
//
// Its secret fields are plain strings. Config itself prints, logs and
// marshals with them redacted, but fmt prints a struct's unexported fields
// without calling their methods, so never keep a Config in an unexported
// field of a struct that might be printed (%v, %+v), and never print such a
// struct.
type Config struct {
	// DatabaseURL (DATABASE_URL, required, secret) is the gray_app
	// connection string, never the owner's.
	DatabaseURL string
	// IDPBaseURL (IDP_BASE_URL, required) is identity's address for
	// server-to-server calls.
	IDPBaseURL string
	// IDPPublicURL (IDP_PUBLIC_URL, required) is identity as browsers see
	// it, and the expected token issuer. It is normalised for comparing
	// with iss exactly: scheme and host in lower case, no default port, no
	// trailing slash, and no query or fragment.
	IDPPublicURL string
	// IDPAudience (IDP_AUDIENCE, required) is the audience session tokens
	// must carry: an https URI registered with identity as a resource, such
	// as https://app.graytasks.com.
	IDPAudience string

	// IDPClientID and IDPClientSecret (IDP_CLIENT_ID, IDP_CLIENT_SECRET;
	// the secret is secret) are optional: browser sign-in fails without
	// them, but the server starts.
	IDPClientID     string
	IDPClientSecret string
	// AppBaseURL (APP_BASE_URL, required) is this app's public origin,
	// normalised to scheme://host[:port] as a browser's Origin gives it:
	// scheme and host in lower case, no default port, no trailing slash. It
	// is the base of the OAuth redirect and what the cross-site check
	// compares Origin with.
	AppBaseURL string
	// APIResourceURL (API_RESOURCE_URL, optional) is the audience of bearer
	// tokens. Empty makes bearer requests answer 503.
	APIResourceURL string
	// MCPResourceURL (MCP_RESOURCE_URL, optional) is the MCP server's OAuth
	// resource, the audience of the tokens /mcp accepts: an http or https
	// URL whose path is exactly /mcp, normalised as AppBaseURL is. /mcp is
	// served only when it is AppBaseURL followed by /mcp (MCPResource);
	// unset, malformed, or on another origin, as a preview's is, /mcp
	// answers 503. A malformed value is not kept: it is "", and
	// MCPOffReason says what was wrong with it.
	MCPResourceURL string
	// mcpProblem is what was wrong with a malformed MCP_RESOURCE_URL, naming
	// the variable and never quoting the value.
	mcpProblem string
	// CLIClientID (CLI_CLIENT_ID, optional) is the client id the
	// command-line client signs in with, a public client registered with
	// identity. It is not secret: GET /api/v1/config gives it to anyone, so
	// the client can start a sign-in. Empty means the CLI cannot sign in.
	CLIClientID string

	// OwnerUserIDs (OWNER_USER_IDS) are the owners' identity user ids
	// (sub), comma-separated, without repeats. An owner may always use
	// Gray, and only an owner may decide who else may (the access page and
	// its routes); anyone else needs an approved row in the database's
	// gray.account_access. Empty means anyone identity knows may use Gray,
	// and nobody is an owner (SignInOpen): for development, tests and
	// previews. Production refuses to start with it empty.
	OwnerUserIDs []uuid.UUID

	// Env (ENV, default local) names the environment.
	Env string
	// LogLevel (LOG_LEVEL, default info) is debug, info, warn or error, in
	// lower case.
	LogLevel string
	// Host (HOST) is the address to listen on; empty, the default, is every
	// interface.
	Host string
	// WebDist (WEB_DIST, default ./web/dist) is the built web app.
	WebDist string
	// SentryDSN (SENTRY_DSN, optional, secret) is where the server sends
	// its errors, the browser's and people's feedback. SentryDSNFile
	// (SENTRY_DSN_FILE, optional, a path, not secret) names a file holding
	// it instead, as a mounted secret provides it; serve reads the file at
	// start-up. At most one may be set. Neither set, an unreadable file or
	// a DSN that does not parse turns reporting off; the server starts
	// either way.
	SentryDSN     string
	SentryDSNFile string

	// Port (PORT, default 3000) is the port to listen on.
	Port int

	// DatabaseMaxConns (DATABASE_MAX_CONNS, default 12) is the most
	// connections the server's pool opens to the database, from
	// MinDatabaseMaxConns to MaxDatabaseMaxConns. Up to four filters may
	// each hold a connection for a few seconds at once, so the pool needs
	// room beside them for every other request. internal/api also sizes
	// its request slots from it: signed-in requests together hold at most
	// this many less four, two for sign-in's lookups of users and two kept
	// back.
	DatabaseMaxConns int

	// Production is true when ENV is prod or production, in any case. It
	// turns on Secure cookies.
	Production bool // Secure cookies
}

// The bounds and default of DATABASE_MAX_CONNS. The minimum is the four
// filters the server runs at once (internal/ops's limiter) plus four
// connections for everything else; a test in cmd/gray-server keeps it in
// step with the limiter.
const (
	DefaultDatabaseMaxConns = 12
	MinDatabaseMaxConns     = 8
	MaxDatabaseMaxConns     = 1000
)

// Load reads the environment through getenv, which is os.Getenv in the
// server and a map in tests. Every value is trimmed of surrounding white
// space, and a required variable that is empty after trimming is missing.
// The returned error lists every problem at once.
func Load(getenv func(string) string) (Config, error) {
	var problems []string
	get := func(name string) string { return strings.TrimSpace(getenv(name)) }
	required := func(name string) string {
		v := get(name)
		if v == "" {
			problems = append(problems, name+" is required")
		}
		return v
	}
	// checkURL validates an optional or already-required URL variable and
	// returns it normalised by normalise, when given one.
	checkURL := func(name, value string, normalise func(name, raw string, u *url.URL) (string, string)) string {
		if value == "" {
			return ""
		}
		u, problem := parseHTTPURL(name, value)
		if problem == "" && normalise != nil {
			value, problem = normalise(name, value, u)
		}
		if problem != "" {
			problems = append(problems, problem)
		}
		return value
	}

	c := Config{
		DatabaseURL:     required("DATABASE_URL"),
		IDPBaseURL:      required("IDP_BASE_URL"),
		IDPPublicURL:    required("IDP_PUBLIC_URL"),
		IDPAudience:     required("IDP_AUDIENCE"),
		AppBaseURL:      required("APP_BASE_URL"),
		IDPClientID:     get("IDP_CLIENT_ID"),
		IDPClientSecret: get("IDP_CLIENT_SECRET"),
		APIResourceURL:  get("API_RESOURCE_URL"),
		MCPResourceURL:  get("MCP_RESOURCE_URL"),
		CLIClientID:     get("CLI_CLIENT_ID"),
		Env:             orDefault(get("ENV"), "local"),
		Host:            get("HOST"),
		WebDist:         orDefault(get("WEB_DIST"), "./web/dist"),
		SentryDSN:       get("SENTRY_DSN"),
		SentryDSNFile:   get("SENTRY_DSN_FILE"),
		Port:            3000,

		DatabaseMaxConns: DefaultDatabaseMaxConns,
	}
	c.Production = strings.EqualFold(c.Env, "prod") || strings.EqualFold(c.Env, "production")

	c.IDPBaseURL = checkURL("IDP_BASE_URL", c.IDPBaseURL, nil)
	c.IDPPublicURL = checkURL("IDP_PUBLIC_URL", c.IDPPublicURL, issuer)
	c.AppBaseURL = checkURL("APP_BASE_URL", c.AppBaseURL, origin)
	c.APIResourceURL = checkURL("API_RESOURCE_URL", c.APIResourceURL, nil)
	// A malformed MCP_RESOURCE_URL turns MCP off rather than stopping the
	// server: MCP is the one part of it that needs the value.
	if c.MCPResourceURL != "" {
		u, problem := parseHTTPURL("MCP_RESOURCE_URL", c.MCPResourceURL)
		if problem == "" {
			c.MCPResourceURL, problem = mcpResource("MCP_RESOURCE_URL", c.MCPResourceURL, u)
		}
		if problem != "" {
			c.MCPResourceURL, c.mcpProblem = "", problem
		}
	}

	if c.SentryDSN != "" && c.SentryDSNFile != "" {
		problems = append(problems, "set SENTRY_DSN or SENTRY_DSN_FILE, not both")
	}

	ids, idProblems := userIDs("OWNER_USER_IDS", get("OWNER_USER_IDS"))
	c.OwnerUserIDs = ids
	problems = append(problems, idProblems...)
	if c.Production && len(ids) == 0 && len(idProblems) == 0 {
		// Empty would let anyone identity knows use production Gray.
		problems = append(problems, "OWNER_USER_IDS is required when ENV is prod or production")
	}
	problems = append(problems, retiredAllowlist(get("ALLOWED_USER_IDS"), ids)...)

	if raw := get("PORT"); raw != "" {
		port, err := strconv.Atoi(raw)
		if err != nil || port < 1 || port > 65535 {
			problems = append(problems, fmt.Sprintf("PORT %q must be a number from 1 to 65535", raw))
		} else {
			c.Port = port
		}
	}

	if raw := get("DATABASE_MAX_CONNS"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < MinDatabaseMaxConns || n > MaxDatabaseMaxConns {
			problems = append(problems, fmt.Sprintf("DATABASE_MAX_CONNS %q must be a number from %d to %d",
				raw, MinDatabaseMaxConns, MaxDatabaseMaxConns))
		} else {
			c.DatabaseMaxConns = n
		}
	}

	switch level := strings.ToLower(get("LOG_LEVEL")); level {
	case "":
		c.LogLevel = "info"
	case "debug", "info", "warn", "error":
		c.LogLevel = level
	default:
		problems = append(problems, fmt.Sprintf("LOG_LEVEL %q must be debug, info, warn or error", get("LOG_LEVEL")))
	}

	if len(problems) > 0 {
		return Config{}, errors.New("config: " + strings.Join(problems, "; "))
	}
	return c, nil
}

// SlogLevel is LogLevel as a slog.Level.
func (c Config) SlogLevel() slog.Level {
	switch c.LogLevel {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func orDefault(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// parseHTTPURL checks that s is an absolute http or https URL with a host,
// no user name or password, and a port from 1 to 65535 if it has one. Its
// problem names the variable and never quotes the value: net/url's parse
// error quotes the whole string, which could hold a password, so it is
// never used.
func parseHTTPURL(name, s string) (*url.URL, string) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Opaque != "" || u.Hostname() == "" {
		return nil, name + " must be an absolute http or https URL with a host"
	}
	if u.User != nil {
		return nil, name + " must not contain a user name or password"
	}
	if _, ok := port(u); !ok {
		return nil, name + " must have a port from 1 to 65535, or none"
	}
	return u, ""
}

// port is u's port as a number, 0 when it has none. ok is false for an
// empty port after a colon, or one outside 1 to 65535.
func port(u *url.URL) (int, bool) {
	if strings.HasSuffix(u.Host, ":") {
		return 0, false
	}
	p := u.Port()
	if p == "" {
		return 0, true
	}
	n, err := strconv.Atoi(p)
	return n, err == nil && n >= 1 && n <= 65535
}

// hostPort is u's scheme, host and port as an origin: scheme and host in
// lower case, and the port only when it is not the scheme's default.
func hostPort(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]" // IPv6
	}
	if n, _ := port(u); n != 0 && !(u.Scheme == "http" && n == 80) && !(u.Scheme == "https" && n == 443) {
		host += ":" + strconv.Itoa(n)
	}
	return u.Scheme + "://" + host
}

// origin normalises APP_BASE_URL, which must be an origin,
// scheme://host[:port], allowing one trailing slash. The cross-site check
// compares it exactly with a browser's Origin, which is in this form.
func origin(name, raw string, u *url.URL) (string, string) {
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return "", name + " must be an origin, scheme://host[:port], with no path, query or fragment"
	}
	return hostPort(u), ""
}

// issuer normalises IDP_PUBLIC_URL, which tokens' iss is compared with
// exactly: the origin as origin gives it, and the path as written, less one
// trailing slash. An issuer has no query or fragment.
func issuer(name, raw string, u *url.URL) (string, string) {
	if u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return "", name + " must have no query or fragment"
	}
	return hostPort(u) + strings.TrimSuffix(u.EscapedPath(), "/"), ""
}

// mcpPath is the path of the MCP server's resource, and of /mcp itself.
const mcpPath = "/mcp"

// mcpResource normalises MCP_RESOURCE_URL: an http or https URL whose path
// is exactly /mcp, with no query or fragment, as origin gives the origin
// and then /mcp. A token's aud is compared with it exactly, and so is
// APP_BASE_URL followed by /mcp (MCPResource).
func mcpResource(name, raw string, u *url.URL) (string, string) {
	if u.Path != mcpPath || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return "", name + " must be an http or https URL whose path is exactly " + mcpPath + ", with no query or fragment"
	}
	return hostPort(u) + mcpPath, ""
}

// MCPResource is the MCP server's resource, and true, when /mcp is served:
// MCP_RESOURCE_URL is set and is APP_BASE_URL followed by /mcp. Otherwise
// it is "" and false, and /mcp answers 503.
func (c Config) MCPResource() (string, bool) {
	if c.MCPResourceURL == "" || c.AppBaseURL == "" || c.MCPResourceURL != c.AppBaseURL+mcpPath {
		return "", false
	}
	return c.MCPResourceURL, true
}

// MCPOffReason says why /mcp is not served, for the start-up log line, or
// "" when it is. It never quotes MCP_RESOURCE_URL.
func (c Config) MCPOffReason() string {
	switch _, on := c.MCPResource(); {
	case on:
		return ""
	case c.mcpProblem != "":
		return c.mcpProblem
	case c.MCPResourceURL == "":
		return "MCP_RESOURCE_URL is not set"
	default:
		return "MCP_RESOURCE_URL is not on APP_BASE_URL's origin"
	}
}

// userIDs parses a list of identity user ids, the variable name. Each entry
// must be a UUID in its usual 36-character form, the form identity's sub
// takes, and not the nil UUID. A repeated id is dropped, the first kept. A
// problem names the entry by its position, never by its value, which could
// be anything pasted there, an email address included.
func userIDs(name, raw string) ([]uuid.UUID, []string) {
	ids := []uuid.UUID{}
	if raw == "" {
		return ids, nil
	}
	var problems []string
	seen := map[uuid.UUID]bool{}
	for i, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		id, err := uuid.Parse(entry)
		switch {
		case err != nil || len(entry) != 36:
			problems = append(problems, fmt.Sprintf("%s entry %d is not a UUID", name, i+1))
		case id == uuid.Nil:
			problems = append(problems, fmt.Sprintf("%s entry %d is the nil UUID", name, i+1))
		case !seen[id]:
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, problems
}

// retiredAllowlist checks ALLOWED_USER_IDS, the name OWNER_USER_IDS had
// when its ids were the whole allowlist. This server never takes an id
// from it. It is read only so that the release before, which reads that
// name alone and with it empty lets anyone in, can keep running on the
// same ConfigMap while a deploy or a rollback moves between the two: the
// ConfigMap may still set it, but only to exactly the ids of
// OWNER_USER_IDS, so that the two releases admit the same owners and the
// old name can never be mistaken for a way to let someone in.
func retiredAllowlist(raw string, owners []uuid.UUID) []string {
	if raw == "" {
		return nil
	}
	ids, problems := userIDs("ALLOWED_USER_IDS", raw)
	if len(problems) > 0 {
		return problems
	}
	same := len(ids) == len(owners)
	for _, id := range ids {
		same = same && slices.Contains(owners, id)
	}
	if !same {
		return []string{"ALLOWED_USER_IDS is retired: unset it, or make it name exactly the ids OWNER_USER_IDS names"}
	}
	return nil
}

// SignInOpen reports whether anyone identity knows may use Gray: true when
// OWNER_USER_IDS lists nobody. The server logs it at start-up.
func (c Config) SignInOpen() bool { return len(c.OwnerUserIDs) == 0 }

const redacted = "[redacted]"

// secret is how a secret value prints: redacted when set, empty when not,
// so a log line still says whether it was set.
func secret(v string) string {
	if v == "" {
		return ""
	}
	return redacted
}

// String prints the configuration with its secrets redacted.
func (c Config) String() string {
	ids := make([]string, len(c.OwnerUserIDs))
	for i, id := range c.OwnerUserIDs {
		ids[i] = id.String()
	}
	quoteSecret := func(v string) string {
		if v == "" {
			return `""`
		}
		return redacted
	}
	return fmt.Sprintf("config.Config{DatabaseURL:%s, IDPBaseURL:%q, IDPPublicURL:%q, IDPAudience:%q, "+
		"IDPClientID:%q, IDPClientSecret:%s, AppBaseURL:%q, APIResourceURL:%q, MCPResourceURL:%q, CLIClientID:%q, OwnerUserIDs:[%s], "+
		"Env:%q, LogLevel:%q, Host:%q, WebDist:%q, SentryDSN:%s, SentryDSNFile:%q, Port:%d, DatabaseMaxConns:%d, Production:%t}",
		quoteSecret(c.DatabaseURL), c.IDPBaseURL, c.IDPPublicURL, c.IDPAudience,
		c.IDPClientID, quoteSecret(c.IDPClientSecret), c.AppBaseURL, c.APIResourceURL, c.MCPResourceURL, c.CLIClientID, strings.Join(ids, " "),
		c.Env, c.LogLevel, c.Host, c.WebDist, quoteSecret(c.SentryDSN), c.SentryDSNFile, c.Port, c.DatabaseMaxConns, c.Production)
}

// Format makes every fmt verb, %d and %#v included, print String, so no
// verb walks the fields and prints a secret.
func (c Config) Format(f fmt.State, _ rune) {
	_, _ = f.Write([]byte(c.String()))
}

// LogValue logs the configuration with its secrets redacted.
func (c Config) LogValue() slog.Value {
	ids := make([]string, len(c.OwnerUserIDs))
	for i, id := range c.OwnerUserIDs {
		ids[i] = id.String()
	}
	return slog.GroupValue(
		slog.String("database_url", secret(c.DatabaseURL)),
		slog.String("idp_base_url", c.IDPBaseURL),
		slog.String("idp_public_url", c.IDPPublicURL),
		slog.String("idp_audience", c.IDPAudience),
		slog.String("idp_client_id", c.IDPClientID),
		slog.String("idp_client_secret", secret(c.IDPClientSecret)),
		slog.String("app_base_url", c.AppBaseURL),
		slog.String("api_resource_url", c.APIResourceURL),
		slog.String("mcp_resource_url", c.MCPResourceURL),
		slog.String("cli_client_id", c.CLIClientID),
		slog.String("owner_user_ids", strings.Join(ids, ",")),
		slog.String("env", c.Env),
		slog.String("log_level", c.LogLevel),
		slog.String("host", c.Host),
		slog.String("web_dist", c.WebDist),
		slog.String("sentry_dsn", secret(c.SentryDSN)),
		slog.String("sentry_dsn_file", c.SentryDSNFile),
		slog.Int("port", c.Port),
		slog.Int("database_max_conns", c.DatabaseMaxConns),
		slog.Bool("production", c.Production),
	)
}

// MarshalJSON encodes the configuration with its secrets redacted.
func (c Config) MarshalJSON() ([]byte, error) {
	type plain Config // no methods, so no recursion
	p := plain(c)
	p.DatabaseURL = secret(c.DatabaseURL)
	p.IDPClientSecret = secret(c.IDPClientSecret)
	p.SentryDSN = secret(c.SentryDSN)
	return json.Marshal(p)
}
