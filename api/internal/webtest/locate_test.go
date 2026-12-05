package webtest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

// What the suite needs besides Docker, and where it finds each. Nothing
// here downloads or builds: a test without one of them skips, saying how to
// get it, or fails when GRAY_REQUIRE_BROWSER is 1.
const (
	// requireBrowserEnv, when 1, turns every skip for a missing app, browser
	// or axe-core into a failure, as GRAY_REQUIRE_DOCKER does for Docker.
	requireBrowserEnv = "GRAY_REQUIRE_BROWSER"
	// webDistEnv is the built app, WEB_DIST for the server; web/dist
	// otherwise.
	webDistEnv = "GRAY_WEB_DIST"
	// chromeEnv is a browser of the runner's own, in place of the pinned one:
	// for a platform with no pin. The suite then says it is not the pinned
	// browser, and checks no version.
	chromeEnv = "GRAY_CHROME"
)

// missing skips t with why, or fails it when GRAY_REQUIRE_BROWSER is 1.
func missing(t testing.TB, why string) {
	t.Helper()
	if os.Getenv(requireBrowserEnv) == "1" {
		t.Fatalf("webtest: %s (%s=1, so this fails rather than skips)", why, requireBrowserEnv)
	}
	t.Skipf("webtest: %s (%s=1 makes this a failure)", why, requireBrowserEnv)
}

// repoRoot is the repository's root, three levels above this package.
func repoRoot(t testing.TB) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("webtest: the repository's root: %v", err)
	}
	for _, want := range []string{"Makefile", "web", "api"} {
		if _, err := os.Stat(filepath.Join(root, want)); err != nil {
			t.Fatalf("webtest: %s is not the repository's root: %v", root, err)
		}
	}
	return root
}

// requireDist returns the built app: GRAY_WEB_DIST, or web/dist. It must
// hold index.html, and, when it is the repository's own web/dist, be newer
// than every file the build reads, so that a test never runs against an app
// older than the source it is reviewed with.
func requireDist(t testing.TB) string {
	t.Helper()
	root := repoRoot(t)
	own := filepath.Join(root, "web", "dist")
	dist := own
	if d := os.Getenv(webDistEnv); d != "" {
		abs, err := filepath.Abs(d)
		if err != nil {
			t.Fatalf("webtest: %s=%s: %v", webDistEnv, d, err)
		}
		dist = abs
	}
	index := filepath.Join(dist, "index.html")
	info, err := os.Stat(index)
	if err != nil {
		missing(t, fmt.Sprintf("the built web app is missing (%s): run `make web-install` and `cd web && npm run build`, "+
			"or set %s to a built app", index, webDistEnv))
	}
	if dist == own {
		if newer, ok := newestSource(t, filepath.Join(root, "web")); ok && newer.mod.After(info.ModTime()) {
			missing(t, fmt.Sprintf("web/dist is older than %s (built %s, changed %s): run `cd web && npm run build`",
				newer.path, info.ModTime().Format(time.RFC3339), newer.mod.Format(time.RFC3339)))
		}
	}
	return dist
}

type sourceFile struct {
	path string
	mod  time.Time
}

// newestSource is the most recently changed file of the app's build inputs
// under web: index.html, the build's configuration and lockfile, public/ and
// src/, leaving out tests, which the build does not read.
func newestSource(t testing.TB, web string) (sourceFile, bool) {
	t.Helper()
	var newest sourceFile
	consider := func(path string, mod time.Time) {
		if mod.After(newest.mod) {
			newest = sourceFile{path: path, mod: mod}
		}
	}
	for _, f := range []string{"index.html", "package.json", "package-lock.json", "vite.config.ts", "tsconfig.json"} {
		if info, err := os.Stat(filepath.Join(web, f)); err == nil {
			consider(filepath.Join("web", f), info.ModTime())
		}
	}
	for _, dir := range []string{"public", "src"} {
		err := filepath.WalkDir(filepath.Join(web, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "test" {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.Contains(d.Name(), ".test.") {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(filepath.Dir(web), path)
			consider(rel, info.ModTime())
			return nil
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("webtest: reading web/%s: %v", dir, err)
		}
	}
	return newest, !newest.mod.IsZero()
}

// requireAxe returns axe-core's browser build, as web/package-lock.json
// pins it and npm ci installed it, and its version. It is read from disk
// and handed to the page through the protocol, never fetched.
func requireAxe(t testing.TB) (src, version string) {
	t.Helper()
	web := filepath.Join(repoRoot(t), "web")
	file := filepath.Join(web, "node_modules", "axe-core", "axe.min.js")
	b, err := os.ReadFile(file)
	if err != nil {
		missing(t, fmt.Sprintf("axe-core is not installed (%s): run `make web-install`", file))
	}
	var lock struct {
		Packages map[string]struct {
			Version string `json:"version"`
		} `json:"packages"`
	}
	raw, err := os.ReadFile(filepath.Join(web, "package-lock.json"))
	if err != nil {
		t.Fatalf("webtest: web/package-lock.json: %v", err)
	}
	if err := json.Unmarshal(raw, &lock); err != nil {
		t.Fatalf("webtest: web/package-lock.json: %v", err)
	}
	pinned := lock.Packages["node_modules/axe-core"].Version
	if pinned == "" {
		t.Fatal("webtest: web/package-lock.json pins no axe-core")
	}
	installed, err := os.ReadFile(filepath.Join(web, "node_modules", "axe-core", "package.json"))
	if err != nil {
		t.Fatalf("webtest: axe-core's package.json: %v", err)
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(installed, &pkg); err != nil {
		t.Fatalf("webtest: axe-core's package.json: %v", err)
	}
	if pkg.Version != pinned {
		missing(t, fmt.Sprintf("web/node_modules holds axe-core %s, not the %s the lockfile pins: run `make web-install`",
			pkg.Version, pinned))
	}
	return string(b), pinned
}

// chromePins are the Makefile's pins of the browser: its version, and the
// SHA-256 of each platform's archive, by Chrome for Testing's platform name.
type chromePins struct {
	Version string
	SHA256  map[string]string
}

// pinVars are the Makefile's variables of each platform's pin.
var pinVars = map[string]string{
	"linux64":     "CHROME_SHA256_LINUX64",
	"linux-arm64": "CHROME_SHA256_LINUX_ARM64",
	"mac-arm64":   "CHROME_SHA256_MAC_ARM64",
	"mac-x64":     "CHROME_SHA256_MAC_X64",
}

var (
	versionLine = regexp.MustCompile(`(?m)^CHROME_VERSION := (\S+)$`)
	versionForm = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$`)
	sha256Form  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// readPins reads the browser's pins from the Makefile.
func readPins(t testing.TB) chromePins {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "Makefile"))
	if err != nil {
		t.Fatalf("webtest: the Makefile: %v", err)
	}
	m := versionLine.FindSubmatch(b)
	if m == nil || !versionForm.Match(m[1]) {
		t.Fatalf("webtest: the Makefile has no line `CHROME_VERSION := <a.b.c.d>`")
	}
	p := chromePins{Version: string(m[1]), SHA256: map[string]string{}}
	for platform, name := range pinVars {
		m := regexp.MustCompile(`(?m)^` + name + ` := (\S+)$`).FindSubmatch(b)
		if m == nil || !sha256Form.Match(m[1]) {
			t.Fatalf("webtest: the Makefile has no line `%s := <sha256>`", name)
		}
		p.SHA256[platform] = string(m[1])
	}
	return p
}

// chromePlatform is Chrome for Testing's name for this machine's platform,
// or "" when it has no pin.
func chromePlatform() string {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "linux/amd64":
		return "linux64"
	case "linux/arm64":
		return "linux-arm64"
	case "darwin/arm64":
		return "mac-arm64"
	case "darwin/amd64":
		return "mac-x64"
	}
	return ""
}

// pinnedBrowser is the browser the suite drives: its path, and the version
// it must report, "" for a browser of GRAY_CHROME, which is not checked.
type pinnedBrowser struct {
	Path    string
	Version string
}

// requireBrowser returns the browser: GRAY_CHROME, or the pinned one make
// e2e-browser unpacked under bin/chrome/, whose marker must name the
// Makefile's version and this platform's SHA-256, so that a browser left by
// an older pin is never used.
func requireBrowser(t testing.TB) pinnedBrowser {
	t.Helper()
	if p := os.Getenv(chromeEnv); p != "" {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("webtest: %s=%s: %v", chromeEnv, p, err)
		}
		t.Logf("webtest: driving %s=%s, not the pinned browser", chromeEnv, p)
		return pinnedBrowser{Path: p}
	}
	pins := readPins(t)
	platform := chromePlatform()
	if platform == "" {
		missing(t, fmt.Sprintf("no browser is pinned for %s/%s: set %s to a Chrome of your own",
			runtime.GOOS, runtime.GOARCH, chromeEnv))
	}
	dir := filepath.Join(repoRoot(t), "bin", "chrome")
	binary := filepath.Join(dir, "chrome-headless-shell-"+platform, "chrome-headless-shell")
	marker := filepath.Join(dir, ".version-"+pins.Version+"-"+platform)
	got, err := os.ReadFile(marker)
	if err != nil {
		missing(t, fmt.Sprintf("the pinned browser (Chrome for Testing %s, %s) is not in bin/chrome/: run `make e2e-browser`",
			pins.Version, platform))
	}
	if strings.TrimSpace(string(got)) != pins.SHA256[platform] {
		missing(t, "bin/chrome/ was unpacked from another archive than the pinned one: run `make e2e-browser`")
	}
	if _, err := os.Stat(binary); err != nil {
		missing(t, fmt.Sprintf("bin/chrome/ has no %s: run `make e2e-browser`", binary))
	}
	return pinnedBrowser{Path: binary, Version: pins.Version}
}
