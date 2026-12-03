package prefs

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ParseServer checks a server's URL and returns it normalized: scheme and
// host in lower case, an IP address in its canonical form, the scheme's
// default port and a trailing "/" dropped. The URL must be https, or http on
// a loopback address (localhost, 127.0.0.0/8 or ::1), since every request
// carries the user's token; and it must have no user name or password, path,
// query or fragment.
//
// Its errors never repeat a user name or password, a query or a fragment.
func ParseServer(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, errors.New("the server address is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("the server address is not a valid URL")
	}
	if u.Scheme == "" || u.Opaque != "" {
		if u.User == nil && u.RawQuery == "" && u.Fragment == "" && !strings.ContainsAny(raw, "@?#") {
			return nil, fmt.Errorf("%s is not a URL: a server address begins with https://", raw)
		}
		return nil, errors.New("the server address is not a URL: it begins with https://")
	}
	if u.User != nil {
		return nil, errors.New("the server address must not contain a user name or password")
	}
	if u.Host == "" {
		return nil, fmt.Errorf("%s://: the server address has no host", u.Scheme)
	}
	if strings.ContainsFunc(u.Host, func(r rune) bool { return r >= utf8.RuneSelf }) {
		// Lower-casing it would follow Unicode's rules, not DNS's (İ becomes
		// i), and its punycode form would name the same server differently.
		return nil, errors.New("the server's host name is not ASCII: write an international name in its punycode form (xn--...)")
	}
	host, port, err := normalizeHost(u)
	if err != nil {
		return nil, err
	}
	shown := u.Scheme + "://" + joinHostPort(host, port)
	switch u.Scheme {
	case "https":
	case "http":
		if !IsLoopback(u) {
			return nil, fmt.Errorf("%s: the server must use https; plain http is allowed only for a loopback address (localhost, 127.0.0.0/8 or ::1)", shown)
		}
	default:
		return nil, fmt.Errorf("%s: the server must use https", shown)
	}
	if u.Path != "" && u.Path != "/" {
		return nil, fmt.Errorf("%s: the server address must have no path (it has %s)", shown, u.EscapedPath())
	}
	if u.RawQuery != "" || u.ForceQuery {
		return nil, fmt.Errorf("%s: the server address must have no query", shown)
	}
	if u.Fragment != "" || u.RawFragment != "" {
		return nil, fmt.Errorf("%s: the server address must have no fragment", shown)
	}
	return &url.URL{Scheme: u.Scheme, Host: joinHostPort(host, port)}, nil
}

// normalizeHost returns u's host in lower case, an IP address in its
// canonical form, and its port as a number without leading zeros, or "" for
// the scheme's default port or none.
func normalizeHost(u *url.URL) (host, port string, err error) {
	host = strings.ToLower(u.Hostname())
	if host == "" {
		return "", "", fmt.Errorf("%s://: the server address has no host", u.Scheme)
	}
	if addr, perr := netip.ParseAddr(host); perr == nil {
		host = addr.String()
	}
	port = u.Port()
	if port != "" {
		n, perr := strconv.Atoi(port)
		if perr != nil || n < 1 || n > 65535 {
			return "", "", fmt.Errorf("%s://%s: the server address has an invalid port", u.Scheme, host)
		}
		port = strconv.Itoa(n)
	}
	if port == defaultPort(strings.ToLower(u.Scheme)) {
		port = ""
	}
	return host, port, nil
}

func defaultPort(scheme string) string {
	switch scheme {
	case "https":
		return "443"
	case "http":
		return "80"
	}
	return ""
}

func joinHostPort(host, port string) string {
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port == "" {
		return host
	}
	return host + ":" + port
}

// IsLoopback reports whether u's host is a loopback address: localhost, an
// address in 127.0.0.0/8, or ::1. An IPv4 address written as IPv6
// (::ffff:127.0.0.1) is not one: the rule is about addresses as they are
// written, and that form is never needed.
func IsLoopback(u *url.URL) bool {
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && !ip.Is4In6() && ip.IsLoopback()
}

// ServerKey identifies a server: "scheme://host[:port]", in lower case, with
// the scheme's default port dropped. Equivalent spellings of one server give
// one key.
func ServerKey(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if addr, err := netip.ParseAddr(host); err == nil {
		host = addr.String()
	}
	port := u.Port()
	if n, err := strconv.Atoi(port); err == nil {
		port = strconv.Itoa(n)
	}
	if port == defaultPort(scheme) {
		port = ""
	}
	return scheme + "://" + joinHostPort(host, port)
}
