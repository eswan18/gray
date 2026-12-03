package cli

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/build"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io"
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

// osFileSets are the only places under internal/cli where code may differ by
// operating system (the plan's Global Constraints), each as dir/base: the
// set is every file in internal/cli/dir named base_<suffix>.go. Together a
// set's files must build exactly once on each of targetOSes, and each of them
// on fewer than all, so a set is x_unix.go (//go:build darwin || linux) and
// x_other.go (//go:build !darwin && !linux), or x_darwin.go, x_linux.go and
// x_other.go, or any other split that covers each target once. A file of a
// set may do anything; any other file of internal/cli or cmd/gray may not
// name an operating system at all. A portable x.go beside a set is no member.
var osFileSets = []string{
	"prefs/timezone",        // the machine's time zone (Task 1)
	"prefs/lock",            // config.toml's lock
	"store/perm",            // the token file's permissions (Task 3)
	"store/keychain",        // the keychain, should go-keyring need replacing on macOS (Task 3)
	"signin/lock",           // the cross-process lock (Task 4)
	"signin/browser",        // opening the browser (Task 4)
	"signin/page",           // where the start page is written, and that only its owner can read it (Task 5 review)
	"picker/terminal",       // the picker's raw mode and its reads of the keys, each waiting a moment at most (Task 11)
	"picker/discard",        // dropping what was typed on the terminal and not read (Task 11)
	"picker/pickertest/pty", // tests only: opening a pseudo-terminal (Task 11)
}

// targetOSes are the operating systems gray is built or compiled for.
var targetOSes = []string{"darwin", "linux", "windows"}

// knownOS are the operating systems Go knows, as a file name suffix or a
// build tag, and "unix", a tag for all the Unix-like ones.
var knownOS = map[string]bool{
	"aix": true, "android": true, "darwin": true, "dragonfly": true, "freebsd": true, "hurd": true,
	"illumos": true, "ios": true, "js": true, "linux": true, "nacl": true, "netbsd": true, "openbsd": true,
	"plan9": true, "solaris": true, "wasip1": true, "windows": true, "zos": true, "unix": true,
}

// knownArch are the architectures Go knows, as a file name suffix.
var knownArch = map[string]bool{
	"386": true, "amd64": true, "arm": true, "arm64": true, "loong64": true, "mips": true, "mipsle": true,
	"mips64": true, "mips64le": true, "ppc64": true, "ppc64le": true, "riscv64": true, "s390x": true,
	"sparc64": true, "wasm": true,
}

// portableSyscall are the names of package syscall that exist on every
// operating system gray is built for, so that using only them is not
// OS-specific code: cmd/gray stops on syscall.SIGTERM and syscall.SIGHUP as
// well as os.Interrupt, restores the terminal at syscall.SIGQUIT (which
// Windows never sends, and where raising it again fails, and gray exits),
// and Run is quiet on syscall.EPIPE, a stdout whose reader has gone.
var portableSyscall = map[string]bool{"SIGTERM": true, "SIGHUP": true, "SIGQUIT": true, "EPIPE": true}

// unixPathPrefixes are the starts of string literals that name a Unix path.
var unixPathPrefixes = []string{"/dev/", "/etc/", "/proc/", "/tmp/", "/usr/", "/var/"}

// sourceFile is a Go file, by its path relative to internal/cli ("cmd/gray/"
// for the binary's own).
type sourceFile struct {
	name string
	src  []byte
}

func TestOSSpecificCodeIsTagged(t *testing.T) {
	roots := []struct{ dir, label string }{
		{".", ""},
		{filepath.Join("..", "..", "cmd", "gray"), "cmd/gray/"},
	}
	var files []sourceFile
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
			files = append(files, sourceFile{root.label + filepath.ToSlash(rel), src})
			return nil
		})
		require.NoError(t, err)
	}
	require.Greater(t, len(files), 5, "the walk found too few files")
	problems, err := portabilityProblems(files)
	require.NoError(t, err)
	assert.Empty(t, problems, "OS-specific code outside the file sets of the Global Constraints:\n%s", strings.Join(problems, "\n"))
}

// portabilityProblems returns a line for each piece of OS-specific code in
// files outside osFileSets, and for each set whose files do not build
// exactly once on each of targetOSes.
func portabilityProblems(files []sourceFile) ([]string, error) {
	var problems []string
	sets := map[string][]string{} // set -> per file, "name: the OSes it builds on"
	coverage := map[string]map[string][]string{}
	for _, f := range files {
		builds, err := buildsOn(f)
		if err != nil {
			return nil, err
		}
		set := fileSet(f.name)
		if set != "" {
			if coverage[set] == nil {
				coverage[set] = map[string][]string{}
			}
			for _, goos := range builds {
				coverage[set][goos] = append(coverage[set][goos], f.name)
			}
			sets[set] = append(sets[set], f.name)
			if len(builds) == len(targetOSes) {
				problems = append(problems, fmt.Sprintf("%s: a file of the OS-specific set %s must build on fewer than all of %s; give it a build constraint or an OS in its name",
					f.name, set, strings.Join(targetOSes, ", ")))
			}
			continue
		}
		found, err := fileProblems(f, builds)
		if err != nil {
			return nil, err
		}
		problems = append(problems, found...)
	}
	names := make([]string, 0, len(sets))
	for set := range sets {
		names = append(names, set)
	}
	slices.Sort(names)
	for _, set := range names {
		for _, goos := range targetOSes {
			if got := coverage[set][goos]; len(got) != 1 {
				problems = append(problems, fmt.Sprintf("the OS-specific set %s builds %d files on %s (%s); it must build exactly one on each of %s",
					set, len(got), goos, strings.Join(got, ", "), strings.Join(targetOSes, ", ")))
			}
		}
	}
	return problems, nil
}

// fileSet is the set of osFileSets that name belongs to, or "".
func fileSet(name string) string {
	dir, file := path.Split(name)
	for _, set := range osFileSets {
		setDir, base := path.Split(set)
		if dir == setDir && strings.HasPrefix(file, base+"_") && strings.HasSuffix(file, ".go") {
			return set
		}
	}
	return ""
}

// buildsOn returns which of targetOSes f builds on, by its name and its
// build constraint, as go build decides, with cgo off as gray is built.
func buildsOn(f sourceFile) ([]string, error) {
	dir, file := path.Split(f.name)
	var out []string
	for _, goos := range targetOSes {
		ctxt := build.Default
		ctxt.GOOS, ctxt.GOARCH, ctxt.CgoEnabled = goos, "amd64", false
		ctxt.OpenFile = func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(f.src)), nil }
		ok, err := ctxt.MatchFile(dir, file)
		if err != nil {
			return nil, fmt.Errorf("matching %s for %s: %w", f.name, goos, err)
		}
		if ok {
			out = append(out, goos)
		}
	}
	return out, nil
}

// fileProblems returns a line for each piece of OS-specific code in f, a
// file of no set that builds on builds.
func fileProblems(f sourceFile, builds []string) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, f.name, f.src, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", f.name, err)
	}
	var problems []string
	report := func(pos token.Pos, format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%s: %s", fset.Position(pos), fmt.Sprintf(format, args...)))
	}
	where := "; OS-specific code belongs in one of the named file sets (osFileSets in portability_test.go)"

	if osName := osInFileName(f.name); osName != "" {
		report(file.Package, "its name makes it build only for %s%s", osName, where)
	}
	if expr := buildConstraint(file); expr != nil {
		if named := osTags(expr); len(named) > 0 {
			report(file.Package, "its build constraint names %s%s", strings.Join(named, ", "), where)
		}
	}
	if len(builds) < len(targetOSes) && osInFileName(f.name) == "" {
		report(file.Package, "builds only on %v of %s%s", builds, strings.Join(targetOSes, ", "), where)
	}

	syscallName, runtimeName := "", ""
	var syscallImport *ast.ImportSpec
	for _, imp := range file.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return nil, fmt.Errorf("%s: import path %s: %w", f.name, imp.Path.Value, err)
		}
		local := path.Base(p)
		if imp.Name != nil {
			local = imp.Name.Name
		}
		switch {
		case p == "syscall":
			syscallImport, syscallName = imp, local
		case p == "runtime":
			runtimeName = local
		case strings.HasPrefix(p, "golang.org/x/sys/"):
			report(imp.Pos(), "imports %s", p)
		}
	}
	if syscallImport != nil {
		var used []string
		if syscallName == "." || syscallName == "_" {
			used = append(used, syscallName)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if x, ok := sel.X.(*ast.Ident); ok && x.Name == syscallName && !portableSyscall[sel.Sel.Name] {
					used = append(used, syscallName+"."+sel.Sel.Name)
				}
			}
			return true
		})
		if len(used) > 0 {
			report(syscallImport.Pos(), "imports syscall for %s", strings.Join(used, ", "))
		}
	}
	isGOOS := func(e ast.Expr) bool {
		sel, ok := ast.Unparen(e).(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "GOOS" {
			return false
		}
		x, ok := sel.X.(*ast.Ident)
		return ok && runtimeName != "" && x.Name == runtimeName
	}

	ast.Inspect(file, func(n ast.Node) bool {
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
		case *ast.SwitchStmt:
			if n.Tag != nil && isGOOS(n.Tag) {
				report(n.Pos(), "switches on runtime.GOOS%s", where)
			}
		case *ast.BinaryExpr:
			if (n.Op == token.EQL || n.Op == token.NEQ) && (isGOOS(n.X) || isGOOS(n.Y)) {
				report(n.Pos(), "compares runtime.GOOS%s", where)
			}
		}
		return true
	})
	return problems, nil
}

// osInFileName is the operating system a file's name restricts it to, as
// go build reads a name (x_GOOS.go, x_GOOS_GOARCH.go), or "".
func osInFileName(name string) string {
	parts := strings.Split(strings.TrimSuffix(path.Base(name), ".go"), "_")
	n := len(parts)
	switch {
	case n >= 3 && knownOS[parts[n-2]] && knownArch[parts[n-1]] && parts[n-2] != "unix":
		return parts[n-2]
	case n >= 2 && knownOS[parts[n-1]] && parts[n-1] != "unix":
		return parts[n-1]
	}
	return ""
}

// buildConstraint returns the file's //go:build expression, or nil.
func buildConstraint(f *ast.File) constraint.Expr {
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
				return nil
			}
			return expr
		}
	}
	return nil
}

// osTags returns the operating systems expr names, in order.
func osTags(expr constraint.Expr) []string {
	var out []string
	var walk func(constraint.Expr)
	walk = func(e constraint.Expr) {
		switch e := e.(type) {
		case *constraint.AndExpr:
			walk(e.X)
			walk(e.Y)
		case *constraint.OrExpr:
			walk(e.X)
			walk(e.Y)
		case *constraint.NotExpr:
			walk(e.X)
		case *constraint.TagExpr:
			if knownOS[e.Tag] && !slices.Contains(out, e.Tag) {
				out = append(out, e.Tag)
			}
		}
	}
	walk(expr)
	return out
}

// TestPortabilityProblemsFindsEachRule checks the guard itself.
func TestPortabilityProblemsFindsEachRule(t *testing.T) {
	file := func(name, src string) sourceFile { return sourceFile{name, []byte(src)} }
	tests := []struct {
		name  string
		files []sourceFile
		want  []string // phrases, one per problem in order; none for clean files
	}{
		{
			name: "clean",
			files: []sourceFile{file("x.go", `package x
import ("os"; "runtime")
type info struct{ OS string }
var i = info{OS: runtime.GOOS}
func f() error { return os.MkdirAll("dir", 0o700) }
func g() (*os.File, error) { return os.OpenFile("f", os.O_CREATE, 0o600) }`)},
		},
		{
			name:  "syscall",
			files: []sourceFile{file("x.go", "package x\nimport \"syscall\"\nfunc f() { _ = syscall.Getuid() }")},
			want:  []string{"x.go:2:8: imports syscall for syscall.Getuid"},
		},
		{
			name:  "renamed syscall",
			files: []sourceFile{file("x.go", "package x\nimport sc \"syscall\"\nfunc f() { _ = sc.Flock }")},
			want:  []string{"imports syscall for sc.Flock"},
		},
		{
			name:  "syscall only for SIGTERM",
			files: []sourceFile{file("x.go", "package x\nimport (\"os\"; \"syscall\")\nvar signals = []os.Signal{os.Interrupt, syscall.SIGTERM}")},
		},
		{
			name:  "x/sys/unix",
			files: []sourceFile{file("x.go", "package x\nimport \"golang.org/x/sys/unix\"\nvar _ = unix.Flock")},
			want:  []string{"imports golang.org/x/sys/unix"},
		},
		{
			name: "Unix paths",
			files: []sourceFile{file("x.go", "package x\nconst a = \"/etc/localtime\"\nconst b = `/usr/share`\nconst c = \"/var/db\"\n"+
				"const d = \"/tmp/x\"\nconst e = \"/dev/tty\"\nconst f = \"/proc/self\"\nconst g = \"/home/ok\"")},
			want: []string{`x.go:2:11: names the Unix path "/etc/localtime"`, `"/usr/share"`, `"/var/db"`, `"/tmp/x"`, `"/dev/tty"`, `"/proc/self"`},
		},
		{
			name:  "Chmod and Perm",
			files: []sourceFile{file("x.go", "package x\nimport \"os\"\nfunc f(fi os.FileInfo) { _ = os.Chmod(\"f\", 0o600); _ = fi.Mode().Perm() }")},
			want:  []string{"calls Chmod", "calls Perm"},
		},
		{
			name: "runtime.GOOS switched on and compared",
			files: []sourceFile{file("x.go", `package x
import rt "runtime"
func f() string { switch rt.GOOS { case "darwin": return "open" }; return "" }
func g() bool { return "linux" == rt.GOOS }
func h() bool { return (rt.GOOS) != "windows" }`)},
			want: []string{"x.go:3:19: switches on runtime.GOOS", "x.go:4:24: compares runtime.GOOS", "x.go:5:24: compares runtime.GOOS"},
		},
		{
			name:  "an OS in a file's name",
			files: []sourceFile{file("prefs/open_darwin.go", "package prefs\n"), file("prefs/open_linux_arm64.go", "package prefs\n")},
			want:  []string{"its name makes it build only for darwin", "its name makes it build only for linux"},
		},
		{
			name: "an OS in a build constraint",
			files: []sourceFile{
				file("x.go", "//go:build !windows\n\npackage x\n"),
				file("y.go", "//go:build darwin || linux || windows\n\npackage x\n"),
				file("z.go", "//go:build unix\n\npackage x\n"),
			},
			want: []string{
				"x.go:3:1: its build constraint names windows", "x.go:3:1: builds only on [darwin linux]",
				"y.go:3:1: its build constraint names darwin, linux, windows",
				"z.go:3:1: its build constraint names unix", "builds only on [darwin linux]",
			},
		},
		{
			name:  "a constraint naming no OS",
			files: []sourceFile{file("x.go", "//go:build go1.22\n\npackage x\n")},
		},
		{
			name: "a set of a unix file and an other file may",
			files: []sourceFile{
				file("prefs/timezone_unix.go", "//go:build darwin || linux\n\npackage prefs\nimport \"syscall\"\nconst p = \"/etc/localtime\"\nvar _ = syscall.Getuid"),
				file("prefs/timezone_other.go", "//go:build !darwin && !linux\n\npackage prefs\nconst p = \"\""),
				file("prefs/timezone.go", "package prefs\n"),
			},
		},
		{
			name: "a set of a file per OS may",
			files: []sourceFile{
				file("signin/browser_darwin.go", "package signin\nimport \"runtime\"\nvar _ = runtime.GOOS == \"darwin\""),
				file("signin/browser_linux.go", "package signin\nconst p = \"/usr/bin/xdg-open\""),
				file("signin/browser_other.go", "//go:build !darwin && !linux\n\npackage signin\n"),
				file("store/keychain_darwin.go", "package store\nconst p = \"/usr/bin/security\""),
				file("store/keychain_other.go", "//go:build !darwin\n\npackage store\n"),
				file("store/keychain.go", "package store\n"),
			},
		},
		{
			name: "a set that misses an OS",
			files: []sourceFile{
				file("signin/browser_darwin.go", "package signin\n"),
				file("signin/browser_other.go", "//go:build !darwin && !linux\n\npackage signin\n"),
			},
			want: []string{"the OS-specific set signin/browser builds 0 files on linux"},
		},
		{
			name: "a set that builds an OS twice",
			files: []sourceFile{
				file("signin/browser_unix.go", "//go:build darwin || linux\n\npackage signin\n"),
				file("signin/browser_linux.go", "package signin\n"),
				file("signin/browser_other.go", "//go:build !darwin && !linux\n\npackage signin\n"),
			},
			want: []string{"builds 2 files on linux (signin/browser_unix.go, signin/browser_linux.go)"},
		},
		{
			name:  "a file of a set needs a constraint",
			files: []sourceFile{file("store/perm_unix.go", "package store\n")},
			want:  []string{"store/perm_unix.go: a file of the OS-specific set store/perm must build on fewer than all"},
		},
		{
			name:  "a constraint alone does not make a set",
			files: []sourceFile{file("prefs/other_unix.go", "//go:build darwin || linux\n\npackage prefs\nconst p = \"/etc/x\"\n")},
			want:  []string{"its build constraint names darwin, linux", "builds only on [darwin linux]", `names the Unix path "/etc/x"`},
		},
		{
			name:  "cmd/gray has no OS-specific set",
			files: []sourceFile{file("cmd/gray/prefs/timezone_unix.go", "//go:build darwin || linux\n\npackage main\nconst p = \"/etc/x\"\n")},
			want:  []string{"its build constraint names darwin, linux", "builds only on", `names the Unix path`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := portabilityProblems(tt.files)
			require.NoError(t, err)
			require.Len(t, got, len(tt.want), "%s", strings.Join(got, "\n"))
			for i, w := range tt.want {
				assert.Contains(t, got[i], w)
			}
		})
	}
}
