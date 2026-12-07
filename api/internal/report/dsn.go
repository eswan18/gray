package report

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// DSN is a parsed Sentry DSN: where envelopes go and the public key that
// signs them. It prints, logs and formats with its key left out; only
// Endpoint and Auth reveal it, to the sender.
type DSN struct {
	key      string
	endpoint string
	host     string
	project  string
}

// errBadDSN is every parse failure. It never quotes the value, which holds
// the key.
var errBadDSN = errors.New("not a Sentry DSN of the form https://KEY@HOST/PROJECT")

// ParseDSN reads raw, {scheme}://{key}[:{secret}]@{host}[:{port}]{path}/{project}
// (Sentry's developer documentation, "Authentication"). The scheme must be
// https, or http for a loopback host (the tests' fake ingest); the
// project is a number. A deprecated secret is accepted and never sent. The
// error quotes nothing of raw.
func ParseDSN(raw string) (DSN, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User == nil || u.Opaque != "" || u.RawQuery != "" || u.Fragment != "" || u.Hostname() == "" {
		return DSN{}, errBadDSN
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && isLoopback(u.Hostname()):
	default:
		return DSN{}, errors.New("a Sentry DSN must be https")
	}
	key := u.User.Username()
	if key == "" || !isToken(key) {
		return DSN{}, errBadDSN
	}
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	cut := strings.LastIndex(path, "/")
	if cut < 0 {
		return DSN{}, errBadDSN
	}
	project := path[cut+1:]
	if n, err := strconv.ParseUint(project, 10, 64); err != nil || n == 0 {
		return DSN{}, errBadDSN
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return DSN{}, errBadDSN
		}
	}
	host := strings.ToLower(u.Host)
	return DSN{
		key:      key,
		host:     host,
		project:  project,
		endpoint: u.Scheme + "://" + host + path[:cut] + "/api/" + project + "/envelope/",
	}, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// isToken reports whether s is a key's shape: letters, digits, - and _.
func isToken(s string) bool {
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// Endpoint is the envelope endpoint, which holds no key.
func (d DSN) Endpoint() string { return d.endpoint }

// IsZero reports whether d is no DSN.
func (d DSN) IsZero() bool { return d.endpoint == "" }

// auth is the X-Sentry-Auth header for client, the sender's name and
// version.
func (d DSN) auth(client string) string {
	return "Sentry sentry_version=7, sentry_client=" + client + ", sentry_key=" + d.key
}

// String is the host and project, never the key.
func (d DSN) String() string {
	if d.IsZero() {
		return "report.DSN{}"
	}
	return "report.DSN{host:" + d.host + ", project:" + d.project + "}"
}

// Format makes every verb print String, so that no verb walks the fields.
func (d DSN) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(d.String())) }

// LogValue logs the host and project only.
func (d DSN) LogValue() slog.Value {
	return slog.GroupValue(slog.String("host", d.host), slog.String("project", d.project))
}

// GoString is String, for %#v.
func (d DSN) GoString() string { return d.String() }
