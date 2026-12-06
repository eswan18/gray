package webwire_test

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/webwire"
	"github.com/eswan18/gray/api/wire"
)

// sources parses the package's non-test files.
func sources(t *testing.T) []*ast.File {
	t.Helper()
	names, err := filepath.Glob("*.go")
	require.NoError(t, err)
	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		require.NoError(t, err)
		files = append(files, f)
	}
	require.NotEmpty(t, files)
	return files
}

// Types lists every exported struct of the package, once each, in order of
// name, as wire.Types does for wire's: what cmd/gentypes writes.
func TestTypesListsEveryStruct(t *testing.T) {
	var declared []string
	for _, f := range sources(t) {
		for _, decl := range f.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.TYPE {
				continue
			}
			for _, spec := range gen.Specs {
				ts := spec.(*ast.TypeSpec)
				if _, ok := ts.Type.(*ast.StructType); ok && ts.Name.IsExported() {
					declared = append(declared, ts.Name.Name)
				}
			}
		}
	}
	require.NotEmpty(t, declared)
	var listed []string
	pkg := reflect.TypeFor[webwire.Home]().PkgPath()
	for _, v := range webwire.Types() {
		rt := reflect.TypeOf(v)
		require.Equalf(t, reflect.Struct, rt.Kind(), "%v is not a struct value", rt)
		require.Equalf(t, pkg, rt.PkgPath(), "%v is not a type of package webwire", rt)
		listed = append(listed, rt.Name())
	}
	assert.ElementsMatch(t, declared, listed, "webwire.Types() must list every exported struct of the package")
	assert.True(t, slices.IsSorted(listed), "webwire.Types() is in order of name: %v", listed)
	assert.Len(t, slices.Compact(slices.Clone(listed)), len(listed), "webwire.Types() lists a type twice")

	// No name is also one of wire's: both are written into one file.
	for _, v := range wire.Types() {
		assert.NotContains(t, listed, reflect.TypeOf(v).Name(), "a type of wire and of webwire share a name")
	}
}

// webwire may import only what wire may, and wire: nothing that pulls in
// pgx, the Postgres parser or anything else of the server's. Checking direct
// imports is enough, since wire's own are held by TestWireImports.
func TestImports(t *testing.T) {
	for _, f := range sources(t) {
		for _, imp := range f.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			require.NoError(t, err)
			first, _, _ := strings.Cut(path, "/")
			stdlib := !strings.Contains(first, ".")
			assert.Truef(t, stdlib || path == "github.com/google/uuid" || path == "github.com/eswan18/gray/api/wire",
				"%s imports %s: webwire may import only the standard library, github.com/google/uuid and wire",
				f.Name.Name, path)
			assert.NotEqualf(t, "database/sql", path, "webwire imports database/sql")
		}
	}
}

// No array of a response is ever null, and every member is always present.
func TestArraysAreNeverNull(t *testing.T) {
	today, err := wire.NewDate(2026, 12, 3)
	require.NoError(t, err)
	members := func(v any) map[string]json.RawMessage {
		t.Helper()
		data, err := json.Marshal(v)
		require.NoError(t, err)
		var m map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(data, &m))
		return m
	}

	home := members(webwire.Home{Today: today})
	assert.Equal(t, `"2026-12-03"`, string(home["today"]))
	assert.Equal(t, `[]`, string(home["sections"]))
	assert.Equal(t, `[]`, string(home["open_counts"]))
	assert.Equal(t, `false`, string(home["ever_had_task"]))
	assert.Len(t, home, 4)

	counts := members(webwire.Home{Today: today, OpenCounts: []webwire.OpenCount{{Count: 3}}})
	assert.JSONEq(t, `[{"project_id":"00000000-0000-0000-0000-000000000000","count":3}]`, string(counts["open_counts"]))

	projectHome := members(webwire.ProjectHome{Today: today})
	assert.Equal(t, `"2026-12-03"`, string(projectHome["today"]))
	assert.Equal(t, `[]`, string(projectHome["sections"]))
	assert.Len(t, projectHome, 3)
	var project map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(projectHome["project"], &project))
	for _, m := range []string{"id", "name", "is_personal", "created_at", "updated_at"} {
		assert.Contains(t, project, m)
	}
	assert.Len(t, project, 5)

	// A section inside a project's home is encoded by its own MarshalJSON too.
	nestedProject := members(webwire.ProjectHome{Today: today, Sections: []webwire.HomeSection{{Key: "later"}}})
	assert.JSONEq(t, `[{"key":"later","name":"","sql":"","count":0,"limit":0,"tasks":[],"hide_when_empty":false,
		"group_by_day":false,"days":[]}]`, string(nestedProject["sections"]))

	section := members(webwire.HomeSection{Key: "ready"})
	assert.Equal(t, `[]`, string(section["tasks"]))
	assert.Equal(t, `[]`, string(section["days"]))
	for _, m := range []string{"key", "name", "sql", "count", "limit", "tasks", "hide_when_empty", "group_by_day", "days"} {
		assert.Contains(t, section, m)
	}
	assert.Len(t, section, 9)

	// A section inside a home is encoded by its own MarshalJSON too.
	nested := members(webwire.Home{Today: today, Sections: []webwire.HomeSection{{Key: "ready"}}})
	assert.JSONEq(t, `[{"key":"ready","name":"","sql":"","count":0,"limit":0,"tasks":[],"hide_when_empty":false,
		"group_by_day":false,"days":[]}]`, string(nested["sections"]))

	day := members(webwire.HomeDay{Date: today, Count: 2})
	assert.JSONEq(t, `{"date":"2026-12-03","count":2}`, mustJSON(t, day))
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	require.NoError(t, err)
	return string(data)
}
