// Package config reads the server's environment once, at start-up, and
// refuses a bad one with every problem listed together (design section 11).
// There is no .env loading.
//
// Three values are secret: DATABASE_URL, IDP_CLIENT_SECRET and SENTRY_DSN.
// No error from Load quotes any variable's value except PORT, ENV and
// LOG_LEVEL, which are never secret, and a Config prints, logs and marshals
// with the secrets redacted.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// Config is the validated environment.
type Config struct {
	// DatabaseURL (DATABASE_URL, required, secret) is the gray_app
	// connection string, never the owner's.
	DatabaseURL string
	// IDPBaseURL (IDP_BASE_URL, required) is identity's address for
	// server-to-server calls.
	IDPBaseURL string
	// IDPPublicURL (IDP_PUBLIC_URL, required) is identity as browsers see
	// it, and the expected token issuer.
	IDPPublicURL string
	// IDPAudience (IDP_AUDIENCE, required) is the audience session tokens
	// must carry: ethanswan:gray.
	IDPAudience string

	// IDPClientID and IDPClientSecret (IDP_CLIENT_ID, IDP_CLIENT_SECRET;
	// the secret is secret) are optional: browser sign-in fails without
	// them, but the server starts.
	IDPClientID     string
	IDPClientSecret string
	// AppBaseURL (APP_BASE_URL, required) is this app's public origin,
	// scheme://host[:port] with no trailing slash: the base of the OAuth
	// redirect and what the cross-site check compares Origin with.
	AppBaseURL string
	// APIResourceURL (API_RESOURCE_URL, optional) is the audience of bearer
	// tokens. Empty makes bearer requests answer 503.
	APIResourceURL string

	// AllowedUserIDs (ALLOWED_USER_IDS) are the identity user ids (sub)
	// that may sign in, comma-separated. Empty means anyone may.
	AllowedUserIDs []uuid.UUID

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
	// SentryDSN (SENTRY_DSN, optional, secret); empty turns Sentry off.
	SentryDSN string

	// Port (PORT, default 3000) is the port to listen on.
	Port int

	// Production is true when ENV is prod or production, in any case. It
	// turns on Secure cookies.
	Production bool // Secure cookies
}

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
	urlVar := func(name, value string) {
		if value != "" && !isHTTPURL(value) {
			problems = append(problems, name+" must be an absolute http or https URL with a host")
		}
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
		Env:             orDefault(get("ENV"), "local"),
		Host:            get("HOST"),
		WebDist:         orDefault(get("WEB_DIST"), "./web/dist"),
		SentryDSN:       get("SENTRY_DSN"),
		Port:            3000,
	}
	c.Production = strings.EqualFold(c.Env, "prod") || strings.EqualFold(c.Env, "production")

	urlVar("IDP_BASE_URL", c.IDPBaseURL)
	urlVar("IDP_PUBLIC_URL", c.IDPPublicURL)
	urlVar("API_RESOURCE_URL", c.APIResourceURL)
	if c.AppBaseURL != "" {
		origin, problem := appOrigin(c.AppBaseURL)
		if problem != "" {
			problems = append(problems, problem)
		}
		c.AppBaseURL = origin
	}

	ids, idProblems := allowedUserIDs(get("ALLOWED_USER_IDS"))
	c.AllowedUserIDs = ids
	problems = append(problems, idProblems...)

	if raw := get("PORT"); raw != "" {
		port, err := strconv.Atoi(raw)
		if err != nil || port < 1 || port > 65535 {
			problems = append(problems, fmt.Sprintf("PORT %q must be a number from 1 to 65535", raw))
		} else {
			c.Port = port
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

// isHTTPURL reports whether s is an absolute http or https URL with a host.
// Its parse error is never returned, because net/url quotes the whole
// string, which could hold a password.
func isHTTPURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.Hostname() != ""
}

// appOrigin checks that s is an origin, scheme://host[:port], allowing one
// trailing slash, which it drops.
func appOrigin(s string) (string, string) {
	const name = "APP_BASE_URL"
	if !isHTTPURL(s) {
		return "", name + " must be an absolute http or https URL with a host"
	}
	u, _ := url.Parse(s)
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || strings.Contains(s, "#") {
		return "", name + " must be an origin, scheme://host[:port], with no user, path, query or fragment"
	}
	return u.Scheme + "://" + u.Host, ""
}

// allowedUserIDs parses ALLOWED_USER_IDS. Each entry must be a UUID in its
// usual 36-character form, the form identity's sub takes. A problem names
// the entry by its position, never by its value, which could be anything
// pasted there, an email address included.
func allowedUserIDs(raw string) ([]uuid.UUID, []string) {
	ids := []uuid.UUID{}
	if raw == "" {
		return ids, nil
	}
	var problems []string
	for i, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		id, err := uuid.Parse(entry)
		if err != nil || len(entry) != 36 {
			problems = append(problems, fmt.Sprintf("ALLOWED_USER_IDS entry %d is not a UUID", i+1))
			continue
		}
		ids = append(ids, id)
	}
	return ids, problems
}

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
	ids := make([]string, len(c.AllowedUserIDs))
	for i, id := range c.AllowedUserIDs {
		ids[i] = id.String()
	}
	quoteSecret := func(v string) string {
		if v == "" {
			return `""`
		}
		return redacted
	}
	return fmt.Sprintf("config.Config{DatabaseURL:%s, IDPBaseURL:%q, IDPPublicURL:%q, IDPAudience:%q, "+
		"IDPClientID:%q, IDPClientSecret:%s, AppBaseURL:%q, APIResourceURL:%q, AllowedUserIDs:[%s], "+
		"Env:%q, LogLevel:%q, Host:%q, WebDist:%q, SentryDSN:%s, Port:%d, Production:%t}",
		quoteSecret(c.DatabaseURL), c.IDPBaseURL, c.IDPPublicURL, c.IDPAudience,
		c.IDPClientID, quoteSecret(c.IDPClientSecret), c.AppBaseURL, c.APIResourceURL, strings.Join(ids, " "),
		c.Env, c.LogLevel, c.Host, c.WebDist, quoteSecret(c.SentryDSN), c.Port, c.Production)
}

// Format makes every fmt verb, %d and %#v included, print String, so no
// verb walks the fields and prints a secret.
func (c Config) Format(f fmt.State, _ rune) {
	_, _ = f.Write([]byte(c.String()))
}

// LogValue logs the configuration with its secrets redacted.
func (c Config) LogValue() slog.Value {
	ids := make([]string, len(c.AllowedUserIDs))
	for i, id := range c.AllowedUserIDs {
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
		slog.String("allowed_user_ids", strings.Join(ids, ",")),
		slog.String("env", c.Env),
		slog.String("log_level", c.LogLevel),
		slog.String("host", c.Host),
		slog.String("web_dist", c.WebDist),
		slog.String("sentry_dsn", secret(c.SentryDSN)),
		slog.Int("port", c.Port),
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
