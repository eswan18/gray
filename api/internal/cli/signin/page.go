package signin

import (
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The start page. gray login does not give the browser opener the sign-in
// address, since another user of the machine can read any program's
// arguments (ps on macOS and Linux) and so learn the address, ask for it
// before the person's browser does, and race the sign-in. It writes a page
// that sends the browser there instead, readable only by the person, in a
// fresh directory only the person can enter, and gives the opener the
// page's path.
//
// To learn the address now, another user must read inside the person's
// own private directory, which only the person (and root) can: that is,
// already be the person. The one-time random path, the rule that a second
// request for the address ends the sign-in, and the hold (StartHold) stay
// as defence in depth.
//
// The page and its directory are removed as soon as the address is first
// served, and on every way LoginOpen returns. A gray that dies first
// leaves them; the next sign-in removes those that are older than
// stalePage, are the person's, and are directories.

const (
	pagePrefix = "gray-sign-in-" // the page's directory, under the base: not hidden
	pageName   = "sign-in.html"
	stalePage  = 10 * time.Minute // well past the longest a sign-in waits (DefaultLoginWait)
)

// startPageText is the whole page: a refresh to the address and a link to it,
// and nothing a browser would run or load.
const startPageText = `<!doctype html>
<html><head>
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'">
<meta name="referrer" content="no-referrer">
<meta http-equiv="refresh" content="0;url=%[1]s">
<title>Signing in to gray</title>
</head><body>
<p><a href="%[1]s">Continue signing in to gray</a></p>
</body></html>
`

// writeStartPage writes the page that sends the browser to address, in a
// fresh directory under base, and returns its path and a function that
// removes it and its directory (once; later calls do nothing). The
// directory is made with mode 0700 and the page with 0600, created only if
// it does not exist; both must then be the person's, of those modes, and
// not links. Nothing is left when it fails.
func writeStartPage(base, address string) (path string, remove func(), err error) {
	if !filepath.IsAbs(base) {
		return "", nil, fmt.Errorf("%s is not an absolute path", base)
	}
	dir, err := os.MkdirTemp(base, pagePrefix+"*")
	if err != nil {
		return "", nil, err
	}
	remove = sync.OnceFunc(func() { _ = os.RemoveAll(dir) })
	fail := func(err error) (string, func(), error) {
		remove()
		return "", nil, err
	}
	if err := checkPrivate(dir, true); err != nil {
		return fail(err)
	}
	path = filepath.Join(dir, pageName)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fail(err)
	}
	_, werr := fmt.Fprintf(f, startPageText, html.EscapeString(address))
	if err := errors.Join(werr, f.Close()); err != nil {
		return fail(err)
	}
	if err := checkPrivate(path, false); err != nil {
		return fail(err)
	}
	return path, remove, nil
}

// removeStalePages removes, under base, the page directories older than
// stalePage at now that are the person's. A link, or anything else, is
// left alone.
func removeStalePages(base string, now time.Time) {
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), pagePrefix) {
			continue // a link's entry is not a directory
		}
		info, err := e.Info()
		if err != nil || !ownedByMe(info) || now.Sub(info.ModTime()) < stalePage {
			continue
		}
		_ = os.RemoveAll(filepath.Join(base, e.Name()))
	}
}
