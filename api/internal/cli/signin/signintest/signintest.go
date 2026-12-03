// Package signintest is for tests only: it reads the page gray login opens
// in the browser, as the browser would, to find the address the page sends
// it to. The gray binary never links it (TestCLIDependencyGraph).
package signintest

import (
	"errors"
	"fmt"
	"html"
	"os"
	"regexp"
)

// pageForm is the whole of the page signin writes: a meta refresh and a
// link to the same address, and nothing a browser would run or load.
var pageForm = regexp.MustCompile(`^<!doctype html>
<html><head>
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'">
<meta name="referrer" content="no-referrer">
<meta http-equiv="refresh" content="0;url=([^"<>]+)">
<title>Signing in to gray</title>
</head><body>
<p><a href="([^"<>]+)">Continue signing in to gray</a></p>
</body></html>
$`)

// PageAddress reads the page at path and returns the address it sends the
// browser to, failing when the page is not of the form signin writes or
// its two addresses differ.
func PageAddress(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	m := pageForm.FindSubmatch(data)
	if m == nil {
		return "", fmt.Errorf("signintest: %s is not gray's sign-in page:\n%s", path, data)
	}
	refresh, link := html.UnescapeString(string(m[1])), html.UnescapeString(string(m[2]))
	if refresh != link {
		return "", errors.New("signintest: the page's refresh and link differ")
	}
	return refresh, nil
}
