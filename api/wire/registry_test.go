package wire_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// wireStructs returns the exported struct types declared in this package's
// non-test source that carry members: those with an exported field. A
// generic type (Optional) and a struct whose fields are all unexported (Date,
// TimeOfDay, which encode themselves) are left out.
func wireStructs(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	fset := token.NewFileSet()
	var names []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		require.NoError(t, err)
		for _, decl := range f.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.TYPE {
				continue
			}
			for _, spec := range gen.Specs {
				ts := spec.(*ast.TypeSpec)
				st, ok := ts.Type.(*ast.StructType)
				if !ok || !ts.Name.IsExported() || ts.TypeParams != nil {
					continue
				}
				if hasExportedField(st) {
					names = append(names, ts.Name.Name)
				}
			}
		}
	}
	return names
}

func hasExportedField(st *ast.StructType) bool {
	for _, field := range st.Fields.List {
		if len(field.Names) == 0 {
			return true // embedded
		}
		for _, n := range field.Names {
			if n.IsExported() {
				return true
			}
		}
	}
	return false
}

// typeNames returns the names of wire.Types(), checking that each is a
// struct of this package, not a pointer.
func typeNames(t *testing.T) []string {
	t.Helper()
	var names []string
	pkg := reflect.TypeFor[wire.Task]().PkgPath()
	for _, v := range wire.Types() {
		rt := reflect.TypeOf(v)
		require.Equalf(t, reflect.Struct, rt.Kind(), "%v is not a struct value", rt)
		require.Equalf(t, pkg, rt.PkgPath(), "%v is not a type of package wire", rt)
		names = append(names, rt.Name())
	}
	return names
}

// Types lists every exported struct of the package that has members, once
// each, in order of name, so that the TypeScript types cover the whole
// wire format.
func TestTypesListsEveryWireStruct(t *testing.T) {
	declared := wireStructs(t)
	require.NotEmpty(t, declared)
	listed := typeNames(t)

	assert.ElementsMatch(t, declared, listed,
		"wire.Types() must list every exported struct of package wire (add the new type to registry.go)")
	assert.True(t, slices.IsSorted(listed), "wire.Types() is in order of name: %v", listed)
	assert.Len(t, slices.Compact(slices.Clone(listed)), len(listed), "wire.Types() lists a type twice")
	assert.NotContains(t, listed, "Date")
	assert.NotContains(t, listed, "TimeOfDay")
}

// NonNullable names only patch types of Types, and only their Optional
// members, by JSON name, each once.
func TestNonNullableNamesOptionalMembers(t *testing.T) {
	types := map[string]reflect.Type{}
	for _, v := range wire.Types() {
		rt := reflect.TypeOf(v)
		types[rt.Name()] = rt
	}
	nn := wire.NonNullable()
	require.NotEmpty(t, nn)
	for name, members := range nn {
		rt, ok := types[name]
		require.Truef(t, ok, "NonNullable names %s, which is not in wire.Types()", name)
		require.NotEmpty(t, members, name)
		assert.Len(t, slices.Compact(slices.Sorted(slices.Values(members))), len(members), "%s repeats a member", name)
		for _, m := range members {
			f, ok := fieldByJSONName(rt, m)
			if !assert.Truef(t, ok, "%s has no member %q", name, m) {
				continue
			}
			assert.Truef(t, strings.HasPrefix(f.Type.Name(), "Optional["),
				"%s.%s is not an Optional, so null is not a question for it", name, f.Name)
		}
	}
}

func fieldByJSONName(rt reflect.Type, name string) (reflect.StructField, bool) {
	for f := range rt.Fields() {
		tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if tag == name {
			return f, true
		}
	}
	return reflect.StructField{}, false
}
