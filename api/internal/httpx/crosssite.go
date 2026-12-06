package httpx

import (
	"mime"
	"net/http"
	"net/url"
	"strings"
)

// msgCrossSite is the message of every cross-site refusal.
const msgCrossSite = "Cross-site request refused"

// CrossSite refuses, with 403 UNAUTHORIZED "Cross-site request refused",
// any request that may have come from another site's page (design section
// 6.4). It runs before authentication.
//
// GET and HEAD pass: they change nothing. Every other method, OPTIONS
// included (there is no CORS support), must have exactly one Content-Type,
// whose media type is application/json in any case, parameters allowed; a
// page on another site cannot send that without a preflight, which this
// server never answers. Then, unless HasAuthorization(r), a header no
// browser sends cross-site without that preflight, it must carry Sec-Fetch-Site or Origin or both, each at most
// once, and each must say same-origin: Sec-Fetch-Site exactly
// "same-origin", and Origin with the scheme, host and port of appBaseURL,
// default ports counted as written and host names compared ignoring case.
// Origin "null" never matches.
//
// appBaseURL is APP_BASE_URL. If it is not an http or https origin, no
// Origin matches it, so the check fails closed.
func CrossSite(appBaseURL string) func(http.Handler) http.Handler {
	app, appOK := parseOrigin(strings.TrimSuffix(appBaseURL, "/"))
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !sameOriginRequest(r, app, appOK) {
				writeEnvelope(w, &Error{Status: http.StatusForbidden, Code: CodeUnauthorized, Message: msgCrossSite})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// JSONOnly is the half of CrossSite that does not look at where a request
// came from: it refuses, with CrossSite's 403, any request but a GET or a
// HEAD that does not have exactly one Content-Type, of media type
// application/json. A page on another site cannot send such a request
// without a preflight, which this server never answers. It is for a route
// that reads no cookie, so that whether a request came from another site
// cannot matter to it, but whose requests come from programs that send no
// Origin, which the other half of CrossSite would refuse: /mcp, whose
// first, unauthenticated request must reach the sign-in challenge.
func JSONOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !jsonContentType(r) {
			writeEnvelope(w, &Error{Status: http.StatusForbidden, Code: CodeUnauthorized, Message: msgCrossSite})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// jsonContentType reports whether r has exactly one Content-Type, whose
// media type is application/json, parameters allowed.
func jsonContentType(r *http.Request) bool {
	contentTypes := r.Header.Values("Content-Type")
	if len(contentTypes) != 1 {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(contentTypes[0])
	return err == nil && mediaType == "application/json"
}

func sameOriginRequest(r *http.Request, app origin, appOK bool) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	if !jsonContentType(r) {
		return false
	}

	if HasAuthorization(r) {
		return true
	}

	sites, origins := r.Header.Values("Sec-Fetch-Site"), r.Header.Values("Origin")
	if len(sites)+len(origins) == 0 || len(sites) > 1 || len(origins) > 1 {
		return false
	}
	if len(sites) == 1 && sites[0] != "same-origin" {
		return false
	}
	if len(origins) == 1 {
		o, ok := parseOrigin(origins[0])
		if !ok || !appOK || o != app {
			return false
		}
	}
	return true
}

// HasAuthorization reports whether r carries an Authorization header, as
// both the cross-site check and the sign-in middleware decide it: the
// header's first value, with surrounding white space trimmed, is not empty.
// Any scheme counts; a later value is not looked at. CrossSite exempts
// exactly these requests from its Origin rule, and the sign-in middleware
// must treat exactly these as bearer requests that ignore cookies, so the
// two cannot disagree about which requests are which.
func HasAuthorization(r *http.Request) bool {
	return strings.TrimSpace(r.Header.Get("Authorization")) != ""
}

// IsOrigin reports whether s is exactly an http or https origin, as a
// browser's Origin header gives one: a scheme and a host, an optional
// port, and nothing else. "null" is not one.
func IsOrigin(s string) bool {
	_, ok := parseOrigin(s)
	return ok
}

// origin is a URL's scheme, host and port, normalised for comparison.
type origin struct{ scheme, host, port string }

// parseOrigin reads s, which must be exactly an http or https origin: a
// scheme and a host, an optional port, and nothing else.
func parseOrigin(s string) (origin, bool) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.Opaque != "" || u.Path != "" || u.RawPath != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(s, "#") {
		return origin{}, false
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	return origin{scheme: u.Scheme, host: strings.ToLower(u.Hostname()), port: port}, true
}
