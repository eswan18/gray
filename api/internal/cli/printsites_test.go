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
}

// printSitesSkipped are the directories not scanned: render and termtext,
// which clean, and the packages only tests link.
var printSitesSkipped = []string{"render", "termtext", "fakeapi", "store/storetest", "internal/golden", "signin/signintest"}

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
				sel.Sel.Name == "Write" && (pkg == nil || pkg.Name != "binary"):
				if !slices.Contains(out, name) {
					out = append(out, name)
				}
			}
			return true
		})
	}
	return out
}
