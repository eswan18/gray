package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The CLI must build without cgo and must never depend on the server's
// database driver, its Postgres parser or any server package but wire (design
// 3 and 10). These tests pin the binary's dependency graph, which is what
// `go build ./cmd/gray` links, not its tests'.

const module = "github.com/eswan18/gray/api"

// targets are the platforms the binary is built for, and Windows, which it
// must compile for though it is not built yet.
var targets = []string{"darwin/arm64", "darwin/amd64", "linux/amd64", "linux/arm64", "windows/amd64"}

// forbiddenPrefixes are third-party import paths the CLI must never link: the
// database driver, the Postgres parser, the migration runner, the test
// containers, the repeat-rule library and the JWT library are all the
// server's.
var forbiddenPrefixes = []string{
	"github.com/jackc/",
	"github.com/pganalyze/",
	"github.com/golang-migrate/",
	"github.com/testcontainers/",
	"github.com/teambition/",
	"github.com/golang-jwt/",
}

// testOnly are packages of the CLI that exist for its tests and must never be
// linked into the binary.
var testOnly = []string{
	module + "/internal/cli/fakeapi",
	module + "/internal/cli/store/storetest",
	module + "/internal/cli/signin/signintest",
	module + "/internal/cli/internal/golden",
	module + "/internal/cli/picker/pickertest",
}

// guardEnv is added to the environment of every go command the guard runs:
// no module proxy and a read-only go.mod, so that a module missing from the
// cache is an error that says to run `go mod download`, never a download.
// The graphs differ by target: the Windows one needs modules no other
// build does.
var guardEnv = []string{"GOPROXY=off", "GOFLAGS=-mod=readonly"}

// goCommand runs the go command in this package's directory with guardEnv
// and extra environment variables, and returns its standard output. It fails
// t with the command's standard error when the command fails.
func goCommand(t *testing.T, env []string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Env = append(append(os.Environ(), guardEnv...), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(goFailure(args, env, err, stderr.String()))
	}
	return stdout.Bytes()
}

// goFailure is goCommand's message for a go command that failed.
func goFailure(args, env []string, err error, stderr string) string {
	msg := fmt.Sprintf("go %s with %v: %v\n%s", strings.Join(args, " "), env, err, stderr)
	if strings.Contains(stderr, "GOPROXY=off") || strings.Contains(stderr, "module lookup disabled") {
		msg += "\nA module is missing from the module cache, and the guard never downloads: run `go mod download` in api/ and test again."
	}
	return msg
}

func TestCLIBuildsWithoutCgo(t *testing.T) {
	out := filepath.Join(t.TempDir(), "gray")
	goCommand(t, []string{"CGO_ENABLED=0"}, "build", "-o", out, ".")
	fi, err := os.Stat(out)
	require.NoError(t, err)
	assert.Positive(t, fi.Size())
}

// listedPackage is what TestCLIDependencyGraph reads of `go list -json`.
type listedPackage struct {
	ImportPath string
	Standard   bool
	CgoFiles   []string
	Imports    []string
}

func TestCLIDependencyGraph(t *testing.T) {
	for _, target := range targets {
		t.Run(target, func(t *testing.T) {
			if problems := targetProblems(t, target); len(problems) > 0 {
				t.Errorf("the gray binary's dependency graph for %s breaks the CLI's rules:\n%s", target, strings.Join(problems, "\n"))
			}
		})
	}
}

// targetProblems lists the gray binary's packages for target twice, with
// cgo on and off, and returns every problem, each naming the setting. The
// import rules apply to both lists: a file may be built only with cgo off
// (//go:build !cgo), as the binary is, or only with it on. The rule against
// cgo applies to the list with cgo on, since with it off go list leaves a
// package's cgo files out and a cgo package looks pure. Only the binary's
// graph is held to the rules, not its tests'. extra are more flags for go
// list, such as an overlay.
func targetProblems(t *testing.T, target string, extra ...string) []string {
	t.Helper()
	goos, goarch, _ := strings.Cut(target, "/")
	var problems []string
	for _, cgo := range []string{"1", "0"} {
		args := append(append([]string{"list"}, extra...), "-deps", "-json=ImportPath,Standard,CgoFiles,Imports", ".")
		out := goCommand(t, []string{"CGO_ENABLED=" + cgo, "GOOS=" + goos, "GOARCH=" + goarch}, args...)
		pkgs, err := decodePackages(out)
		require.NoError(t, err)
		require.NotEmpty(t, pkgs)
		require.Equal(t, module+"/cmd/gray", pkgs[len(pkgs)-1].ImportPath, "go list -deps lists the package itself last")
		for _, p := range graphProblems(module+"/cmd/gray", pkgs, cgo == "1") {
			problems = append(problems, "  with CGO_ENABLED="+cgo+": "+strings.TrimPrefix(p, "  "))
		}
	}
	return problems
}

// decodePackages reads the stream of JSON objects `go list -json` prints.
func decodePackages(out []byte) ([]listedPackage, error) {
	var pkgs []listedPackage
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p listedPackage
		err := dec.Decode(&p)
		if errors.Is(err, io.EOF) {
			return pkgs, nil
		}
		if err != nil {
			return nil, fmt.Errorf("decoding go list's output: %w", err)
		}
		pkgs = append(pkgs, p)
	}
}

// graphProblems returns one line for each package of the graph that breaks a
// rule, with the chain of imports that brings it in from root. checkCgo
// applies the rule against cgo, which only a list made with cgo on can see.
func graphProblems(root string, pkgs []listedPackage, checkCgo bool) []string {
	var problems []string
	for _, p := range pkgs {
		if p.Standard {
			continue
		}
		var why []string
		if checkCgo && len(p.CgoFiles) > 0 {
			why = append(why, "uses cgo ("+strings.Join(p.CgoFiles, ", ")+")")
		}
		for _, prefix := range forbiddenPrefixes {
			if strings.HasPrefix(p.ImportPath, prefix) {
				why = append(why, "is under "+prefix+", which only the server may use")
			}
		}
		if p.ImportPath == module || strings.HasPrefix(p.ImportPath, module+"/") {
			switch {
			case testOnlyPackage(p.ImportPath):
				why = append(why, "exists only for tests")
			case !allowedOwnPackage(p.ImportPath):
				why = append(why, "is a package of this module other than wire and the CLI's own")
			}
		}
		for _, w := range why {
			problems = append(problems, fmt.Sprintf("  %s %s\n    via %s", p.ImportPath, w, strings.Join(chain(root, p.ImportPath, pkgs), " -> ")))
		}
	}
	return problems
}

// allowedOwnPackage reports whether the binary may link path, a package of
// this module: wire, cmd/gray, and internal/cli and the packages under it,
// except those that exist only for tests.
func allowedOwnPackage(path string) bool {
	if testOnlyPackage(path) {
		return false
	}
	return path == module+"/wire" ||
		path == module+"/cmd/gray" ||
		path == module+"/internal/cli" ||
		strings.HasPrefix(path, module+"/internal/cli/")
}

// testOnlyPackage reports whether path is one of testOnly or under one.
func testOnlyPackage(path string) bool {
	for _, p := range testOnly {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

// chain returns the shortest chain of imports from root to target.
func chain(root, target string, pkgs []listedPackage) []string {
	imports := make(map[string][]string, len(pkgs))
	for _, p := range pkgs {
		imports[p.ImportPath] = p.Imports
	}
	prev := map[string]string{root: ""}
	queue := []string{root}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == target {
			var path []string
			for p := target; p != ""; p = prev[p] {
				path = append(path, p)
			}
			slices.Reverse(path)
			return path
		}
		for _, next := range imports[cur] {
			if _, seen := prev[next]; !seen {
				prev[next] = cur
				queue = append(queue, next)
			}
		}
	}
	return []string{root, "…", target}
}

// TestGraphProblemsFindsEachRule checks the guard itself, on a made-up graph
// that breaks every rule once.
func TestGraphProblemsFindsEachRule(t *testing.T) {
	root := module + "/cmd/gray"
	cli := module + "/internal/cli"
	pkgs := []listedPackage{
		{ImportPath: "fmt", Standard: true, CgoFiles: []string{"standard.go"}},
		{ImportPath: "github.com/jackc/pgx/v5"},
		{ImportPath: module + "/internal/db", Imports: []string{"github.com/jackc/pgx/v5"}},
		{ImportPath: "example.com/cgolib", CgoFiles: []string{"lib.go"}},
		{ImportPath: module + "/internal/cli/fakeapi"},
		{ImportPath: module + "/internal/cli/store/storetest"},
		{ImportPath: module + "/internal/cli/internal/golden"},
		{ImportPath: module + "/wire"},
		{ImportPath: module + "/internal/cli/prefs"},
		{ImportPath: "github.com/spf13/cobra"},
		{ImportPath: cli, Imports: []string{
			"fmt", module + "/internal/db", "example.com/cgolib", module + "/internal/cli/fakeapi",
			module + "/internal/cli/store/storetest", module + "/internal/cli/internal/golden",
			module + "/wire", module + "/internal/cli/prefs", "github.com/spf13/cobra",
		}},
		{ImportPath: root, Imports: []string{cli}},
	}
	problems := graphProblems(root, pkgs, true)
	all := strings.Join(problems, "\n")
	for _, want := range []string{
		"github.com/jackc/pgx/v5 is under github.com/jackc/",
		module + "/internal/db is a package of this module",
		"example.com/cgolib uses cgo (lib.go)",
		module + "/internal/cli/fakeapi exists only for tests",
		module + "/internal/cli/store/storetest exists only for tests",
		module + "/internal/cli/internal/golden exists only for tests",
		"via " + root + " -> " + cli + " -> " + module + "/internal/db -> github.com/jackc/pgx/v5",
	} {
		assert.Contains(t, all, want)
	}
	assert.Len(t, problems, 6, all)
	for _, allowed := range []string{"fmt ", module + "/wire ", module + "/internal/cli/prefs ", "github.com/spf13/cobra "} {
		assert.NotContains(t, all, "  "+allowed)
	}

	// Without the cgo rule, for the list made with cgo off, the rest stand.
	problems = graphProblems(root, pkgs, false)
	assert.Len(t, problems, 5)
	assert.NotContains(t, strings.Join(problems, "\n"), "uses cgo")
}

// overlay writes the Go source src as if it were the file name in
// internal/cli, through `go list -overlay`, and returns the overlay's flag;
// nothing in the tree changes.
func overlay(t *testing.T, name, src string) string {
	t.Helper()
	dir := t.TempDir()
	backing := filepath.Join(dir, "src.go")
	require.NoError(t, os.WriteFile(backing, []byte(src), 0o600))
	target, err := filepath.Abs(filepath.Join("..", "..", "internal", "cli", name))
	require.NoError(t, err)
	_, err = os.Stat(target)
	require.ErrorIs(t, err, os.ErrNotExist, "the overlay must add a file, not replace one")
	data, err := json.Marshal(map[string]map[string]string{"Replace": {target: backing}})
	require.NoError(t, err)
	file := filepath.Join(dir, "overlay.json")
	require.NoError(t, os.WriteFile(file, data, 0o600))
	return "-overlay=" + file
}

func TestGuardSeesTheGraphOfEitherCgoSetting(t *testing.T) {
	const db = `import _ "` + module + `/internal/db"`

	// Built only with cgo off, as the binary is: caught in that list alone,
	// which a guard that listed with cgo on would never see.
	problems := targetProblems(t, "linux/amd64", overlay(t, "zz_guard_nocgo.go", "//go:build !cgo\n\npackage cli\n\n"+db+"\n"))
	all := strings.Join(problems, "\n")
	assert.Contains(t, all, "with CGO_ENABLED=0: "+module+"/internal/db is a package of this module")
	assert.Contains(t, all, "with CGO_ENABLED=0: github.com/jackc/pgx/v5")
	assert.NotContains(t, all, "with CGO_ENABLED=1")

	// Built only with cgo on: caught in the other list.
	problems = targetProblems(t, "linux/amd64", overlay(t, "zz_guard_cgo.go", "//go:build cgo\n\npackage cli\n\n"+db+"\n"))
	all = strings.Join(problems, "\n")
	assert.Contains(t, all, "with CGO_ENABLED=1: "+module+"/internal/db is a package of this module")
	assert.NotContains(t, all, "with CGO_ENABLED=0")

	// A test file may import what it likes: only the binary's graph is held
	// to the rules.
	problems = targetProblems(t, "linux/amd64", overlay(t, "zz_guard_test.go", "package cli\n\n"+db+"\n"))
	assert.Empty(t, problems)
}

func TestGuardNeverDownloads(t *testing.T) {
	// The guard's go commands run with no module proxy and a read-only
	// go.mod, so a missing module fails with a clear message rather than
	// reaching the network.
	assert.Contains(t, guardEnv, "GOPROXY=off")
	assert.Contains(t, guardEnv, "GOFLAGS=-mod=readonly")
	msg := goFailure([]string{"list"}, nil, errors.New("exit status 1"),
		"go: github.com/x/y@v1.0.0: module lookup disabled by GOPROXY=off")
	assert.Contains(t, msg, "go mod download")
}

// buildGray builds the gray binary with cgo off into a temporary directory
// and returns its path.
func buildGray(t *testing.T) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "gray")
	goCommand(t, []string{"CGO_ENABLED=0"}, "build", "-o", out, ".")
	return out
}

func TestGODEBUGThatPrintsHeadersIsRefused(t *testing.T) {
	// GODEBUG=http2debug makes Go's HTTP/2 client print every request's
	// headers, the Authorization header among them, which no redaction can
	// reach: gray refuses to run under it, with one line saying why.
	gray := buildGray(t)
	run := func(godebug string) (int, string, string) {
		cmd := exec.Command(gray, "version")
		cmd.Env = append(os.Environ(), "GODEBUG="+godebug, "GRAY_CONFIG_DIR="+t.TempDir())
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		code := 0
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		} else {
			require.NoError(t, err)
		}
		return code, stdout.String(), stderr.String()
	}
	for _, v := range []string{"http2debug=1", "http2debug=2", "madvdontneed=1,http2debug=2", "http1debug=1",
		"xhttp2debug=2", "foo=http2debug=2"} {
		code, stdout, stderr := run(v)
		assert.Equal(t, 1, code, v)
		assert.Empty(t, stdout, v)
		assert.Equal(t, 1, strings.Count(stderr, "\n"), "one line: %q", stderr)
		assert.Contains(t, stderr, "GODEBUG", v)
	}
	for _, v := range []string{"", "http2debug=0", "madvdontneed=1"} {
		code, stdout, stderr := run(v)
		assert.Equal(t, 0, code, "%s: %s", v, stderr)
		assert.Contains(t, stdout, "gray ", v)
	}
}
