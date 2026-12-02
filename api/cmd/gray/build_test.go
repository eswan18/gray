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
	module + "/internal/cli/internal/golden",
}

// goCommand runs the go command in this package's directory with extra
// environment variables, and returns its standard output. It fails t with
// the command's standard error when the command fails.
func goCommand(t *testing.T, env []string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("go %s with %v: %v\n%s", strings.Join(args, " "), env, err, stderr.String())
	}
	return stdout.Bytes()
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
			goos, goarch, _ := strings.Cut(target, "/")
			// CGO_ENABLED=1, so that a package's cgo files are listed: with
			// cgo off, go list leaves them out and a cgo package looks pure.
			out := goCommand(t, []string{"CGO_ENABLED=1", "GOOS=" + goos, "GOARCH=" + goarch},
				"list", "-deps", "-json=ImportPath,Standard,CgoFiles,Imports", ".")
			pkgs, err := decodePackages(out)
			require.NoError(t, err)
			require.NotEmpty(t, pkgs)
			assert.Equal(t, module+"/cmd/gray", pkgs[len(pkgs)-1].ImportPath, "go list -deps lists the package itself last")
			if problems := graphProblems(module+"/cmd/gray", pkgs); len(problems) > 0 {
				t.Errorf("the gray binary's dependency graph for %s breaks the CLI's rules:\n%s", target, strings.Join(problems, "\n"))
			}
		})
	}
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
// rule, with the chain of imports that brings it in from root.
func graphProblems(root string, pkgs []listedPackage) []string {
	var problems []string
	for _, p := range pkgs {
		if p.Standard {
			continue
		}
		var why []string
		if len(p.CgoFiles) > 0 {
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
	problems := graphProblems(root, pkgs)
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
}
