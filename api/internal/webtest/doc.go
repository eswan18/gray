// Package webtest runs the web app against the real server in a real
// browser: the server's handler in-process, as gray-server serve builds it,
// over a test database (migrated) and the stub identity, serving the built
// app from WEB_DIST on a loopback port, and the pinned headless Chrome (Chrome
// for Testing's chrome-headless-shell) driven through the DevTools protocol
// with github.com/chromedp/chromedp. A user signs in through the browser, by
// the server's real /oauth/login, the stub identity and the callback, never
// by planted cookies.
//
// It is test files only, like internal/clitest and internal/deploytest, so no
// build but its tests compiles it and nothing can import it: the browser
// driver reaches neither binary (TestTheBrowserDriverStaysInTests). Its tests
// may import the server's packages, which they start, and wire.
//
// Its tests need Docker (testdb), cgo (the filter parser), the built app
// (make web-install, then npm run build in web/) and the pinned browser
// (make e2e-browser). Without the app or the browser they skip, saying what
// is missing; with GRAY_REQUIRE_BROWSER=1, as in the Web end to end job and
// make web-e2e, they fail instead. Without Docker they skip, or fail with
// GRAY_REQUIRE_DOCKER=1. Nothing here downloads or builds anything.
//
//	make web-install && make web-e2e     # builds the app, fetches the browser, runs the suite
//
// The browser reaches only loopback: every name it would resolve resolves to
// nothing, and no proxy is used. It runs in a fixed time zone and locale
// (testZone, testLocale), whatever the machine's, and every wait in the
// suite is on a condition, bounded by stepTimeout, never a sleep.
package webtest
