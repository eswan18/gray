package webtest

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The suite's guards, which need neither the browser, the app nor Docker.

const module = "github.com/eswan18/gray/api"

// browserDriver is the import path prefix of the browser driver and its
// protocol types: test files of this package only.
const browserDriver = "github.com/chromedp/"

// listed is what TestTheBrowserDriverStaysInTests reads of `go list -json`.
type listed struct {
	ImportPath   string
	Imports      []string
	TestImports  []string
	XTestImports []string
	Deps         []string
}

// goList runs go list in the module's root as the CLI's guard does: no
// module proxy and a read-only go.mod, so that a module missing from the
// cache is an error, never a download.
func goList(t *testing.T, args ...string) []listed {
	t.Helper()
	cmd := exec.Command("go", append([]string{"list", "-json=ImportPath,Imports,TestImports,XTestImports,Deps"}, args...)...)
	cmd.Dir = filepath.Join("..", "..")
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOFLAGS=-mod=readonly")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("go list %s: %v\n%s\n(a module missing from the cache? run `go mod download` in api/)",
			strings.Join(args, " "), err, stderr.String())
	}
	var out []listed
	dec := json.NewDecoder(&stdout)
	for {
		var p listed
		err := dec.Decode(&p)
		if errors.Is(err, io.EOF) {
			return out
		}
		require.NoError(t, err)
		out = append(out, p)
	}
}

// TestTheBrowserDriverStaysInTests: chromedp and its protocol types are
// imported by this package's test files and by nothing else, so neither the
// server's binary nor the CLI's, nor any package either links, depends on
// them. (The CLI's own guard, TestCLIDependencyGraph, holds its graph to
// wire and internal/cli; this holds every package's.)
func TestTheBrowserDriverStaysInTests(t *testing.T) {
	pkgs := goList(t, "./...")
	require.NotEmpty(t, pkgs)
	var sawHere bool
	for _, p := range pkgs {
		for _, dep := range append(slices.Clone(p.Imports), p.Deps...) {
			if strings.HasPrefix(dep, browserDriver) {
				t.Errorf("%s depends on %s outside its tests", p.ImportPath, dep)
			}
		}
		for _, imp := range append(slices.Clone(p.TestImports), p.XTestImports...) {
			if !strings.HasPrefix(imp, browserDriver) {
				continue
			}
			if p.ImportPath == module+"/internal/webtest" {
				sawHere = true
				continue
			}
			t.Errorf("%s's tests import %s; only internal/webtest's may", p.ImportPath, imp)
		}
	}
	assert.True(t, sawHere, "go list saw no test of internal/webtest import the driver: is this guard still looking?")
	for _, binary := range []string{"./cmd/gray-server", "./cmd/gray"} {
		for _, p := range goList(t, binary) {
			for _, dep := range p.Deps {
				assert.False(t, strings.HasPrefix(dep, browserDriver), "%s links %s", binary, dep)
			}
		}
	}
}

// TestThisPackageIsTestsOnly: its one file that is not a test is doc.go,
// which holds the package comment and imports nothing, so nothing can
// import this package and no build but its tests compiles it.
func TestThisPackageIsTestsOnly(t *testing.T) {
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	var plain []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
			plain = append(plain, e.Name())
		}
	}
	assert.Equal(t, []string{"doc.go"}, plain)
	f, err := parser.ParseFile(token.NewFileSet(), "doc.go", nil, parser.ImportsOnly)
	require.NoError(t, err)
	assert.Empty(t, f.Imports, "doc.go imports nothing")
}

// TestTheBrowserIsPinned: the Makefile pins one version and a SHA-256 for
// each platform scripts/fetch-chrome.sh knows, and make e2e-browser hands
// the script every pin.
func TestTheBrowserIsPinned(t *testing.T) {
	pins := readPins(t)
	root := repoRoot(t)
	makefile, err := os.ReadFile(filepath.Join(root, "Makefile"))
	require.NoError(t, err)
	script, err := os.ReadFile(filepath.Join(root, "scripts", "fetch-chrome.sh"))
	require.NoError(t, err)

	target := regexp.MustCompile(`(?m)^e2e-browser:\n((?:\t.*\n)+)`).FindSubmatch(makefile)
	require.NotNil(t, target, "the Makefile has no e2e-browser target")
	recipe := strings.ReplaceAll(string(target[1]), "\\\n", " ")
	assert.Contains(t, recipe, "scripts/fetch-chrome.sh $(CHROME_VERSION)")
	var known []string
	for _, m := range regexp.MustCompile(`platform=([a-z0-9-]+) ;;`).FindAllSubmatch(script, -1) {
		known = append(known, string(m[1]))
	}
	slices.Sort(known)
	var pinned []string
	for platform, name := range pinVars {
		pinned = append(pinned, platform)
		assert.Contains(t, recipe, platform+"=$("+name+")", "make e2e-browser does not hand the script %s's pin", platform)
		assert.Regexp(t, `^[0-9a-f]{64}$`, pins.SHA256[platform])
	}
	slices.Sort(pinned)
	assert.Equal(t, known, pinned, "the platforms fetch-chrome.sh knows are the ones the Makefile pins")
	assert.Regexp(t, `^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$`, pins.Version)
	assert.Contains(t, string(script), "https://storage.googleapis.com/chrome-for-testing-public/$version/$platform/$name.zip",
		"the one address the browser is downloaded from")
}

// probeParallel runs TestParallelProbe, in a child process of this test
// binary.
const probeParallel = "GRAY_WEBTEST_PROBE_PARALLEL"

// TestParallelProbe is a test that calls t.Parallel and then New; it runs
// only as TestAParallelTestIsRefused's child.
func TestParallelProbe(t *testing.T) {
	if os.Getenv(probeParallel) != "1" {
		t.Skip("run by TestAParallelTestIsRefused")
	}
	t.Parallel()
	New(t)
	t.Error("New let a parallel test through")
}

// TestAParallelTestIsRefused: a test that uses the harness and runs in
// parallel fails at once, before any server, database or browser starts.
func TestAParallelTestIsRefused(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestParallelProbe$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), probeParallel+"=1")
	out, err := cmd.CombinedOutput()
	require.Error(t, err, "%s", out)
	assert.Contains(t, string(out), errParallel)
	assert.NotContains(t, string(out), "New let a parallel test through")
	assert.NotContains(t, string(out), "are ready", "nothing was started")
}
