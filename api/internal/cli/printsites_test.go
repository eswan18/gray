package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// printSites are the places outside render and termtext that write to an
// output stream (fmt.Fprint*, fmt.Print*, io.WriteString, a Write method),
// each as "file:function", and why what it writes is safe: gray's own text,
// or text cleaned before it is written. A new one fails
// TestEveryPrintSiteIsKnown until it is added here with its reason, so no
// later change can print the server's, identity's, a keychain's or the
// environment's text raw without noticing (review M2).
var printSites = map[string]string{
	"version.go:newVersionCmd":                 "gray's version and the Go build's, from the binary",
	"config_cmd.go:app.configGet":              "each line is a key and its value, cleaned (render.Clean)",
	"session.go:app.notice":                    "cleans every notice itself (termtext.CleanCut)",
	"app.go:run":                               `"interrupted" and the command's path, gray's own words and names`,
	"task_list.go:app.filterCaret":             "render.FilterCaret's lines, cleaned, and gray's own hints",
	"confirm.go:app.confirm":                   "the question, cleaned and wrapped by questionText, and a newline",
	"filter.go:app.printExpression":            "a saved filter's expression: cleaned on a terminal; exact only off one, for $(gray filter show NAME)",
	"login.go:app.login":                       "the token file's path and the server cleaned; the name cleaned by whoName",
	"login.go:app.logout":                      "the server, a URL prefs.ParseServer has checked, in gray's words",
	"prefs/prefs.go:writeAndClose":             "config.toml, a file, not a terminal",
	"store/file.go:writePrivate":               "the token file, not a terminal",
	"store/tokens.go:Tokens.Format":            "[redacted], gray's own",
	"store/tokens.go:Secret.Format":            "[redacted], gray's own",
	"signin/session.go:Session.Format":         "[redacted], gray's own",
	"signin/login.go:Pending.Format":           "[redacted], gray's own",
	"signin/page.go:writeStartPage":            "the start page, a file for the browser, its address HTML-escaped",
	"signin/pages.go:writePageStatus":          "fixed pages for the browser, not a terminal",
	"signin/pages.go:refuse":                   "a fixed refusal for the browser, not a terminal",
	"signin/login.go:LoginOpen":                "gray's own lines; errors cleaned (cleanText); addresses gray built from checked settings",
	"signin/login.go:showAuthorizationAddress": "gray's own lines, and the authorization address gray built from checked settings",
	"../../cmd/gray/main.go:main":              "gray's own line, and SystemEnv's error, which is gray's own",
	"../../cmd/gray/main.go:stopNow":           "msgStopNow, gray's own line",
	"picker/picker.go:session.draw":            "the picker's frame (draw.go): every line cleaned and cut to the terminal by an upper bound of its width, and only the picker's five fixed control sequences",
	"picker/picker.go:session.end":             "the picker's erase: its fixed control sequences alone",
	"picker/picker.go:Abandon":                 "the picker's erase at a second stop signal: its fixed control sequences alone",
}

// printSitesSkipped are the directories not scanned: render and termtext,
// which clean, and the packages only tests link.
var printSitesSkipped = []string{"render", "termtext", "fakeapi", "store/storetest", "internal/golden", "signin/signintest",
	"picker/pickertest"}

func TestEveryPrintSiteIsKnown(t *testing.T) {
	found := map[string]bool{}
	var unknown []string
	for _, root := range []string{".", "../../cmd/gray"} {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel := filepath.ToSlash(p)
			if d.IsDir() {
				if d.Name() == "testdata" || slices.Contains(printSitesSkipped, rel) {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			for _, site := range printCalls(t, p) {
				key := rel + ":" + site
				found[key] = true
				if _, ok := printSites[key]; !ok {
					unknown = append(unknown, key)
				}
			}
			return nil
		})
		require.NoError(t, err)
	}
	assert.Empty(t, unknown, "writes to an output stream that printSites does not know: add each with why it is safe, "+
		"or print through render")
	for key := range printSites {
		assert.True(t, found[key], "printSites lists %s, which writes nothing now: remove it", key)
	}
}

// printCalls returns the function, "Recv.Name" or "Name", of each call in
// path's file that writes to an output stream.
func printCalls(t *testing.T, path string) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, 0)
	require.NoError(t, err)
	var out []string
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		name := fn.Name.Name
		if fn.Recv != nil && len(fn.Recv.List) == 1 {
			recv := fn.Recv.List[0].Type
			if star, ok := recv.(*ast.StarExpr); ok {
				recv = star.X
			}
			if id, ok := recv.(*ast.Ident); ok {
				name = id.Name + "." + name
			}
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, _ := sel.X.(*ast.Ident)
			switch {
			case pkg != nil && pkg.Name == "fmt" && (strings.HasPrefix(sel.Sel.Name, "Fprint") || strings.HasPrefix(sel.Sel.Name, "Print")),
				pkg != nil && pkg.Name == "io" && sel.Sel.Name == "WriteString",
				sel.Sel.Name == "Write" && (pkg == nil || pkg.Name != "binary"),
				// cobra's own printing, to the streams root.SetOut and SetErr
				// give it (Task 9 review, M1), and its completion messages,
				// to the process's stderr (Task 10 review).
				(pkg == nil || pkg.Name != "fmt") && slices.Contains(cobraPrints, sel.Sel.Name),
				pkg != nil && pkg.Name == "cobra" && slices.Contains(cobraCompPrints, sel.Sel.Name):
				if !slices.Contains(out, name) {
					out = append(out, name)
				}
			}
			return true
		})
	}
	return out
}

// cobraPrints are cobra.Command's methods that print to its streams.
var cobraPrints = []string{"Print", "Println", "Printf", "PrintErr", "PrintErrln", "PrintErrf"}

// cobraCompPrints are cobra's functions that print a completion's message
// or debug line to the process's stderr.
var cobraCompPrints = []string{"CompError", "CompErrorln", "CompDebug", "CompDebugln"}

// cobraStreams are cobra.Command's methods that give its streams, which
// root.SetOut and SetErr make the process's.
var cobraStreams = []string{"OutOrStdout", "OutOrStderr", "ErrOrStderr"}

// streamSites are the functions outside render and termtext that refer to
// an output stream (Env.Stdout or Env.Stderr, or the process's own) other
// than to hand it to a function of render, each as "file:function", and
// why that is safe. A new one fails TestEveryStreamUseIsKnown, whatever it
// then does with the stream: io.Copy, a bufio.Writer over it, or handing it
// to another package (review M4).
var streamSites = map[string]string{
	"app.go:SystemEnv":               "fills Env with the process's streams",
	"app.go:run":                     "\"interrupted\" and the usage hint, gray's own words; render.Error for the rest",
	"app.go:Env.withDefaults":        "puts io.Discard where a caller left a stream nil",
	"root.go:newRootCmd":             "cobra's help, usage and completion scripts, gray's own text",
	"session.go:app.notice":          "cleans every notice itself (termtext.CleanCut)",
	"root.go:app.setUp":              "--verbose's log: slog's text handler, which quotes every value it does not leave plain",
	"signin/browser.go:startBrowser": "sets the browser process's streams to nothing",
	"login.go:app.login":             "the sign-in's prompt and notices, which signin cleans; the stored-in and signed-in lines cleaned",
	"login.go:app.logout":            "the server, a URL prefs.ParseServer has checked, in gray's words",
	"config_cmd.go:app.configGet":    "each line is a key and its value, cleaned (render.Clean)",
	"task_list.go:app.filterCaret":   "render.FilterCaret's lines, cleaned, and gray's own hints",
	"confirm.go:app.confirm":         "the question, cleaned and wrapped by questionText, and a newline",
	"filter.go:app.printExpression":  "a saved filter's expression: cleaned on a terminal; exact only off one, for $(gray filter show NAME)",
	"version.go:newVersionCmd":       "gray's version and the Go build's, from the binary",
	"pick.go:app.pickTask":           "hands stderr to the picker, which cleans and cuts every line it draws (picker/picker.go:session.draw)",
	"../../cmd/gray/main.go:main":    "SystemEnv's error, gray's own, and the process's streams for Run",
}

// TestEveryStreamUseIsKnown: outside render, termtext and the test-only
// packages, a reference to an output stream (a field or variable named
// Stdout or Stderr) is either the first argument of a call to a function
// of render, which cleans what it writes, or in a function streamSites
// lists with a reason.
func TestEveryStreamUseIsKnown(t *testing.T) {
	found := map[string]bool{}
	var unknown []string
	for _, root := range []string{".", "../../cmd/gray"} {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel := filepath.ToSlash(p)
			if d.IsDir() {
				if d.Name() == "testdata" || slices.Contains(printSitesSkipped, rel) {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			for _, site := range streamUses(t, p) {
				key := rel + ":" + site
				found[key] = true
				if _, ok := streamSites[key]; !ok && !slices.Contains(unknown, key) {
					unknown = append(unknown, key)
				}
			}
			return nil
		})
		require.NoError(t, err)
	}
	assert.Empty(t, unknown, "uses of an output stream that streamSites does not know: print through render, "+
		"or add each with why it is safe")
	for key := range streamSites {
		assert.True(t, found[key], "streamSites lists %s, which uses no stream now: remove it", key)
	}
}

// streamUses returns the function, "Recv.Name" or "Name", of each
// reference in path's file to a field or variable named Stdout or Stderr
// that is not the first argument of a call to render.
func streamUses(t *testing.T, path string) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, 0)
	require.NoError(t, err)
	var out []string
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		name := fn.Name.Name
		if fn.Recv != nil && len(fn.Recv.List) == 1 {
			recv := fn.Recv.List[0].Type
			if star, ok := recv.(*ast.StarExpr); ok {
				recv = star.X
			}
			if id, ok := recv.(*ast.Ident); ok {
				name = id.Name + "." + name
			}
		}
		// The streams handed to render as its writer.
		toRender := map[ast.Expr]bool{}
		ast.Inspect(fn, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "render" {
					toRender[call.Args[0]] = true
				}
			}
			return true
		})
		ast.Inspect(fn, func(n ast.Node) bool {
			var named string
			switch x := n.(type) {
			case *ast.SelectorExpr:
				named = x.Sel.Name
			case *ast.Ident:
				named = x.Name
			default:
				return true
			}
			if (named == "Stdout" || named == "Stderr") && !toRender[n.(ast.Expr)] && !slices.Contains(out, name) {
				if _, isKey := n.(*ast.Ident); isKey {
					// The selector's own Sel, or a key in a composite literal,
					// is seen through the selector or the literal.
					return true
				}
				out = append(out, name)
			}
			return true
		})
		// cobra's streams, asked of a command (Task 9 review, M1).
		ast.Inspect(fn, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || toRender[call] {
				return true
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && slices.Contains(cobraStreams, sel.Sel.Name) &&
				!slices.Contains(out, name) {
				out = append(out, name)
			}
			return true
		})
		// A composite literal's key (Stdout: os.Stdout) is a reference too.
		ast.Inspect(fn, func(n ast.Node) bool {
			kv, ok := n.(*ast.KeyValueExpr)
			if !ok {
				return true
			}
			if id, ok := kv.Key.(*ast.Ident); ok && (id.Name == "Stdout" || id.Name == "Stderr") && !slices.Contains(out, name) {
				out = append(out, name)
			}
			return true
		})
	}
	return out
}
