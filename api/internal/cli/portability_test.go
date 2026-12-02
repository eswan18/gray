package cli

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// osSpecificFiles are the only files under internal/cli that may hold code
// that differs by operating system (the plan's Global Constraints), as
// patterns relative to internal/cli: the cross-process lock, the token file's
// permissions, the machine's time zone and opening the browser. Each set is
// one file per build constraint of osConstraints. No file of cmd/gray is one.
var osSpecificFiles = []string{
	"signin/lock_*.go",
	"store/perm_*.go",
	"prefs/timezone_*.go",
	"signin/browser_*.go",
}

// osConstraints are the build constraints an OS-specific file carries.
var osConstraints = []string{"darwin || linux", "!darwin && !linux"}

// portableSyscall are the names of package syscall that exist on every
// operating system Go supports, so that using only them is not OS-specific
// code: cmd/gray stops on syscall.SIGTERM as well as os.Interrupt.
var portableSyscall = map[string]bool{"SIGTERM": true}

// unixPathPrefixes are the starts of string literals that name a Unix path.
var unixPathPrefixes = []string{"/etc/", "/usr/", "/var/", "/tmp/"}

func TestOSSpecificCodeIsTagged(t *testing.T) {
	roots := []struct{ dir, label string }{
		{".", ""},
		{filepath.Join("..", "..", "cmd", "gray"), "cmd/gray/"},
	}
	var problems []string
	checked := 0
	for _, root := range roots {
		err := filepath.WalkDir(root.dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root.dir, p)
			if err != nil {
				return fmt.Errorf("relative path of %s: %w", p, err)
			}
			src, err := os.ReadFile(p)
			if err != nil {
				return fmt.Errorf("reading %s: %w", p, err)
			}
			found, err := portabilityProblems(root.label+filepath.ToSlash(rel), src)
			if err != nil {
				return err
			}
			problems = append(problems, found...)
			checked++
			return nil
		})
		require.NoError(t, err)
	}
	assert.Empty(t, problems, "OS-specific code outside the tagged files of the Global Constraints:\n%s", strings.Join(problems, "\n"))
	assert.Greater(t, checked, 5, "the walk found too few files")
}

// portabilityProblems returns a line for each piece of OS-specific code in
// the Go source src, named name, unless the file is one of osSpecificFiles
// carrying one of osConstraints; and a line if such a file lacks its
// constraint.
func portabilityProblems(name string, src []byte) ([]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", name, err)
	}

	isOSFile := slices.ContainsFunc(osSpecificFiles, func(pattern string) bool {
		ok, err := path.Match(pattern, name)
		return err == nil && ok
	})
	constrained := slices.Contains(osConstraints, buildConstraint(f))
	if isOSFile && !constrained {
		return []string{fmt.Sprintf("%s: an OS-specific file must carry //go:build %s", name, strings.Join(osConstraints, " or //go:build "))}, nil
	}
	if isOSFile {
		return nil, nil
	}

	var problems []string
	report := func(pos token.Pos, format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%s: %s", fset.Position(pos), fmt.Sprintf(format, args...)))
	}

	syscallName := ""
	var syscallImport *ast.ImportSpec
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return nil, fmt.Errorf("%s: import path %s: %w", name, imp.Path.Value, err)
		}
		switch {
		case p == "syscall":
			syscallImport = imp
			syscallName = "syscall"
			if imp.Name != nil {
				syscallName = imp.Name.Name
			}
		case strings.HasPrefix(p, "golang.org/x/sys/"):
			report(imp.Pos(), "imports %s", p)
		}
	}
	if syscallImport != nil {
		var used []string
		if syscallName == "." || syscallName == "_" {
			used = append(used, syscallName)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == syscallName && !portableSyscall[sel.Sel.Name] {
				used = append(used, syscallName+"."+sel.Sel.Name)
			}
			return true
		})
		if len(used) > 0 {
			report(syscallImport.Pos(), "imports syscall for %s", strings.Join(used, ", "))
		}
	}

	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BasicLit:
			if n.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(n.Value)
			if err != nil {
				return true
			}
			for _, prefix := range unixPathPrefixes {
				if strings.HasPrefix(s, prefix) {
					report(n.Pos(), "names the Unix path %q", s)
				}
			}
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "Chmod" || sel.Sel.Name == "Perm") {
				report(n.Pos(), "calls %s, which sets or reads permission bits", sel.Sel.Name)
			}
		}
		return true
	})
	return problems, nil
}

// buildConstraint returns the file's //go:build expression, or "".
func buildConstraint(f *ast.File) string {
	for _, g := range f.Comments {
		if g.Pos() > f.Package {
			break
		}
		for _, c := range g.List {
			if !constraint.IsGoBuild(c.Text) {
				continue
			}
			expr, err := constraint.Parse(c.Text)
			if err != nil {
				return ""
			}
			return expr.String()
		}
	}
	return ""
}

// TestPortabilityProblemsFindsEachRule checks the guard itself.
func TestPortabilityProblemsFindsEachRule(t *testing.T) {
	tests := []struct {
		name, file, src string
		want            []string // phrases, one per problem; none for a clean file
	}{
		{
			name: "clean",
			file: "x.go",
			src: `package x
import "os"
func f() error { return os.MkdirAll("dir", 0o700) }
func g() (*os.File, error) { return os.OpenFile("f", os.O_CREATE, 0o600) }`,
		},
		{
			name: "syscall",
			file: "x.go",
			src: `package x
import "syscall"
func f() { _ = syscall.Getuid() }`,
			want: []string{"x.go:2:8: imports syscall for syscall.Getuid"},
		},
		{
			name: "renamed syscall",
			file: "x.go",
			src: `package x
import sc "syscall"
func f() { _ = sc.Flock }`,
			want: []string{"imports syscall for sc.Flock"},
		},
		{
			name: "syscall only for SIGTERM",
			file: "x.go",
			src: `package x
import ("os"; "syscall")
var signals = []os.Signal{os.Interrupt, syscall.SIGTERM}`,
		},
		{
			name: "x/sys/unix",
			file: "x.go",
			src: `package x
import "golang.org/x/sys/unix"
var _ = unix.Flock`,
			want: []string{"imports golang.org/x/sys/unix"},
		},
		{
			name: "Unix paths",
			file: "x.go",
			src:  "package x\nconst a = \"/etc/localtime\"\nconst b = `/usr/share`\nconst c = \"/var/db\"\nconst d = \"/tmp/x\"\nconst e = \"/home/ok\"",
			want: []string{
				`x.go:2:11: names the Unix path "/etc/localtime"`, `"/usr/share"`, `"/var/db"`, `"/tmp/x"`,
			},
		},
		{
			name: "Chmod and Perm",
			file: "x.go",
			src: `package x
import "os"
func f(fi os.FileInfo) { _ = os.Chmod("f", 0o600); _ = fi.Mode().Perm() }`,
			want: []string{"calls Chmod", "calls Perm"},
		},
		{
			name: "a tagged file may",
			file: "prefs/timezone_unix.go",
			src: `//go:build darwin || linux

package prefs
import "syscall"
const p = "/etc/localtime"
var _ = syscall.Getuid`,
		},
		{
			name: "its counterpart may",
			file: "signin/lock_other.go",
			src: `//go:build !darwin && !linux

package signin
const p = "/tmp/x"`,
		},
		{
			name: "a tagged file needs its constraint",
			file: "store/perm_unix.go",
			src:  "package store\n",
			want: []string{"store/perm_unix.go: an OS-specific file must carry //go:build"},
		},
		{
			name: "a tagged file needs one of the two constraints",
			file: "signin/browser_unix.go",
			src:  "//go:build linux\n\npackage signin\n",
			want: []string{"an OS-specific file must carry"},
		},
		{
			name: "a constraint alone does not make a file OS-specific",
			file: "prefs/other_unix.go",
			src:  "//go:build darwin || linux\n\npackage prefs\nconst p = \"/etc/x\"\n",
			want: []string{`names the Unix path "/etc/x"`},
		},
		{
			name: "cmd/gray has no OS-specific file",
			file: "cmd/gray/prefs/timezone_unix.go",
			src:  "//go:build darwin || linux\n\npackage main\nconst p = \"/etc/x\"\n",
			want: []string{`names the Unix path`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := portabilityProblems(tt.file, []byte(tt.src))
			require.NoError(t, err)
			require.Len(t, got, len(tt.want), "%s", strings.Join(got, "\n"))
			for i, w := range tt.want {
				assert.Contains(t, got[i], w)
			}
		})
	}
}
