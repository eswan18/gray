package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/store"
)

// Tokens are never printed (Global Constraints). Types that hold them
// redact themselves under every verb fmt asks them about, but fmt asks
// nothing about %p, and under a verb it does not know it prints a value's
// fields raw. So the guard is in two parts: no code of the binary hands a
// value that holds a token to a printer or an encoder at all, and the
// value that does hold one, store.Secret, keeps it where no printer looks.

// tokenTypes hold a token, by design: a Secret, the Tokens made of them,
// and the sign-in's Session and Pending, which hold Tokens behind a
// function. A type that has one of these in a field, an element or behind
// a pointer holds a token too.
var tokenTypes = map[string]bool{
	module + "/internal/cli/store.Secret":   true,
	module + "/internal/cli/store.Tokens":   true,
	module + "/internal/cli/signin.Session": true,
	module + "/internal/cli/signin.Pending": true,
}

// printers are the packages whose functions and methods print or encode
// what they are given.
var printers = map[string]bool{
	"fmt": true, "log": true, "log/slog": true, "encoding/json": true, "encoding/xml": true,
	"encoding/gob": true, "text/template": true, "html/template": true, "net/http/httputil": true,
}

// exportPackage is what the guard reads of `go list -export -json`.
type exportPackage struct {
	ImportPath string
	Dir        string
	GoFiles    []string
	Export     string
	Standard   bool
}

func TestNoTokenIsHandedToAPrinter(t *testing.T) {
	out := goCommand(t, []string{"CGO_ENABLED=0"}, "list", "-export", "-deps",
		"-json=ImportPath,Dir,GoFiles,Export,Standard", ".")
	var pkgs []exportPackage
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p exportPackage
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else {
			require.NoError(t, err)
		}
		pkgs = append(pkgs, p)
	}
	exports := map[string]string{}
	for _, p := range pkgs {
		exports[p.ImportPath] = p.Export
	}
	fset := token.NewFileSet()
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		file, ok := exports[path]
		if !ok || file == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(file)
	})

	checked := 0
	for _, p := range pkgs {
		if p.Standard || !allowedOwnPackage(p.ImportPath) {
			continue
		}
		var files []*ast.File
		for _, name := range p.GoFiles {
			f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, parser.ParseComments)
			require.NoError(t, err)
			files = append(files, f)
		}
		info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{}}
		conf := types.Config{Importer: imp}
		_, err := conf.Check(p.ImportPath, fset, files, info)
		require.NoError(t, err, "type-checking %s", p.ImportPath)
		checked++
		for _, f := range files {
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				callee := calleeOf(call, info)
				if callee == nil || callee.Pkg() == nil || !printers[callee.Pkg().Path()] {
					return true
				}
				for _, arg := range call.Args {
					if tv, ok := info.Types[arg]; ok && holdsToken(tv.Type, map[types.Type]bool{}) {
						t.Errorf("%s: %s.%s is given %s, which holds a token", fset.Position(arg.Pos()),
							callee.Pkg().Path(), callee.Name(), tv.Type)
					}
				}
				return true
			})
		}
	}
	assert.Greater(t, checked, 8, "the CLI's packages were checked")
}

// calleeOf is the function or method call calls, or nil.
func calleeOf(call *ast.CallExpr, info *types.Info) types.Object {
	switch fn := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		return info.Uses[fn]
	case *ast.SelectorExpr:
		if sel, ok := info.Selections[fn]; ok {
			return sel.Obj()
		}
		return info.Uses[fn.Sel]
	}
	return nil
}

// holdsToken reports whether a value of type typ holds a token: it is one
// of tokenTypes, or has one in a field, an element, a key or behind a
// pointer. A function, a channel or an interface is not looked inside, as
// fmt does not look inside them either.
func holdsToken(typ types.Type, seen map[types.Type]bool) bool {
	if seen[typ] {
		return false
	}
	seen[typ] = true
	switch t := typ.(type) {
	case *types.Named:
		if obj := t.Obj(); obj.Pkg() != nil && tokenTypes[obj.Pkg().Path()+"."+obj.Name()] {
			return true
		}
		return holdsToken(t.Underlying(), seen)
	case *types.Alias:
		return holdsToken(types.Unalias(t), seen)
	case *types.Pointer:
		return holdsToken(t.Elem(), seen)
	case *types.Slice:
		return holdsToken(t.Elem(), seen)
	case *types.Array:
		return holdsToken(t.Elem(), seen)
	case *types.Map:
		return holdsToken(t.Key(), seen) || holdsToken(t.Elem(), seen)
	case *types.Struct:
		for i := range t.NumFields() {
			if holdsToken(t.Field(i).Type(), seen) {
				return true
			}
		}
	}
	return false
}

func TestNoFormatStringUsesThePointerVerb(t *testing.T) {
	pointerVerb := regexp.MustCompile(`%[-+# 0-9.*\[\]]*p`)
	root := filepath.Join("..", "..", "internal", "cli")
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".go") {
			files = append(files, path)
		}
		return err
	})
	require.NoError(t, err)
	fset := token.NewFileSet()
	checked := 0
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		require.NoError(t, err)
		checked++
		ast.Inspect(f, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				s, err := strconv.Unquote(lit.Value)
				if err == nil && pointerVerb.MatchString(strings.ReplaceAll(s, "%%", "")) {
					t.Errorf("%s: %q uses %%p, which prints any value raw", fset.Position(lit.Pos()), s)
				}
			}
			return true
		})
	}
	assert.Greater(t, checked, 50)
}

// TestASecretIsNeverPrinted puts a Secret, and Tokens of them, in every
// shape a printer could meet, under every verb and flag fmt has, and in
// slog's handlers and the encoders: the secret's text never appears.
func TestASecretIsNeverPrinted(t *testing.T) {
	value := "tok-" + strconv.FormatInt(int64(os.Getpid()), 36) + "-a1b2c3d4e5f6g7h8i9"
	s := store.NewSecret(value)
	tok := store.Tokens{Access: s, Refresh: store.NewSecret(value + "-refresh")}
	type holder struct {
		S   store.Secret
		T   store.Tokens
		P   *store.Secret
		Any any
	}
	shapes := map[string]any{
		"Secret": s, "*Secret": &s, "Tokens": tok, "*Tokens": &tok,
		"struct": holder{S: s, T: tok, P: &s, Any: s}, "*struct": &holder{S: s, T: tok, P: &s, Any: &tok},
		"slice": []store.Secret{s}, "array": [1]store.Tokens{tok}, "map": map[string]store.Secret{"k": s},
		"**Secret": func() **store.Secret { p := &s; return &p }(),
	}
	var verbs []string
	for v := 'a'; v <= 'z'; v++ {
		verbs = append(verbs, "%"+string(v), "%#"+string(v), "%+"+string(v), "%08"+string(v), "%-9.4"+string(v))
	}
	for v := 'A'; v <= 'Z'; v++ {
		verbs = append(verbs, "%"+string(v), "%#"+string(v))
	}
	for name, v := range shapes {
		var outs []string
		for _, verb := range verbs {
			outs = append(outs, fmt.Sprintf(verb, v))
		}
		outs = append(outs, fmt.Sprint(v), fmt.Sprintln(v), fmt.Errorf("x: %v", v).Error())
		var text, js bytes.Buffer
		slog.New(slog.NewTextHandler(&text, nil)).Info("m", "v", v, slog.Any("a", v))
		slog.New(slog.NewJSONHandler(&js, nil)).Info("m", "v", v, slog.Any("a", v))
		outs = append(outs, text.String(), js.String())
		if b, err := json.Marshal(v); err == nil {
			outs = append(outs, string(b))
		}
		if b, err := xml.Marshal(v); err == nil {
			outs = append(outs, string(b))
		}
		for _, out := range outs {
			for _, secret := range []string{value, value[4:16], value + "-refresh"} {
				if strings.Contains(out, secret) {
					t.Errorf("%s: %q shows the secret", name, out)
				}
			}
		}
	}
	assert.Equal(t, value, s.Reveal(), "Reveal, and only Reveal, gives it")
}
