package main

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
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

// committed is the generated file, relative to this package: the web app's
// types, web/src/api/types.gen.ts (TYPES_FILE in the Makefile).
const committed = "../../../web/src/api/types.gen.ts"

func renderType(t *testing.T, v any) string {
	t.Helper()
	g, err := newGenerator(allTypes(), wire.NonNullable())
	require.NoError(t, err)
	text, err := g.render(reflect.TypeOf(v))
	require.NoError(t, err)
	return text
}

// Representative types, written out by hand from their Go definitions: a
// response with every kind of member, a patch, a create request, a type
// that holds another, and one that embeds another.
func TestGoldenTypes(t *testing.T) {
	assert.Equal(t, `export interface Task {
  id: UUID;
  short_id: string;
  project_id: UUID;
  project_name: string;
  title: string;
  description: string | null;
  priority: number;
  due_date: DateString | null;
  display_due_date: DateString | null;
  due_time: TimeString | null;
  ready_date: DateString | null;
  ready_lead_days: number | null;
  rrule: string | null;
  repeat_mode: string | null;
  overdue_mode: string;
  completed_at: DateTime | null;
  labels: string[];
  label_ids: UUID[];
  is_overdue: boolean;
  is_ready: boolean;
  is_recurring: boolean;
  is_expired: boolean;
  parent_task_id: UUID | null;
  assignee_id: UUID | null;
  position: string | null;
  created_by: UUID;
  created_at: DateTime;
  updated_at: DateTime;
}
`, renderType(t, wire.Task{}))

	// Absent, null or a value: every member is optional, and null is
	// allowed except where the server refuses it.
	assert.Equal(t, `export interface TaskPatch {
  title?: string;
  description?: string | null;
  priority?: number;
  due_date?: DateString | null;
  due_time?: TimeString | null;
  ready_date?: DateString | null;
  ready_lead_days?: number | null;
  rrule?: string | null;
  repeat_mode?: string | null;
  overdue_mode?: string;
}
`, renderType(t, wire.TaskPatch{}))

	// A create request's optional members may be left out, as encoding a
	// nil one does, or null, which the server reads as absent.
	assert.Equal(t, `export interface TaskCreate {
  title: string;
  project_id?: UUID | null;
  description?: string | null;
  priority?: number | null;
  due_date?: DateString | null;
  due_time?: TimeString | null;
  ready_date?: DateString | null;
  ready_lead_days?: number | null;
  rrule?: string | null;
  repeat_mode?: string | null;
  overdue_mode?: string | null;
  completed_at?: DateTime | null;
  label_ids?: UUID[];
}
`, renderType(t, wire.TaskCreate{}))

	assert.Equal(t, `export interface MoveResult {
  task: Task;
  removed_labels: string[];
}
`, renderType(t, wire.MoveResult{}))

	// The username is a string, "" when unknown, never null.
	assert.Equal(t, `export interface User {
  id: UUID;
  username: string;
  display_name: string | null;
  timezone: string;
  personal_project_id: UUID;
  new_task_repeat_mode: string;
  new_task_overdue_mode: string;
  today: DateString;
  owner: boolean;
}
`, renderType(t, wire.User{}))

	// An embedded struct is a base interface, as encoding/json promotes
	// its members.
	assert.Equal(t, `export interface TaskListParams extends ListParams {
  where?: string | null;
  filter_id?: UUID | null;
  project_id?: UUID | null;
  q?: string | null;
}
`, renderType(t, wire.TaskListParams{}))

	// The web app's own types (internal/webwire) are written beside wire's,
	// each marked as not the public API.
	assert.Equal(t, `/** The web app's own (api/internal/webwire): not the public API; it changes with the web app. */
export interface HomeDay {
  date: DateString;
  count: number;
}
`, renderType(t, webwire.HomeDay{}))
	assert.Equal(t, `/** The web app's own (api/internal/webwire): not the public API; it changes with the web app. */
export interface HomeSection {
  key: string;
  name: string;
  sql: string;
  count: number;
  limit: number;
  tasks: Task[];
  hide_when_empty: boolean;
  group_by_day: boolean;
  days: HomeDay[];
}
`, renderType(t, webwire.HomeSection{}))
}

// The file holds wire's types and webwire's, and only webwire's are marked
// as the web app's own.
func TestOnlyWebwiresTypesAreMarkedInternal(t *testing.T) {
	require.Len(t, allTypes(), len(wire.Types())+len(webwire.Types()))
	for _, v := range wire.Types() {
		assert.NotContains(t, renderType(t, v), internalDoc, "%T is the public API's", v)
	}
	for _, v := range webwire.Types() {
		assert.True(t, strings.HasPrefix(renderType(t, v), internalDoc), "%T is the web app's own", v)
	}
	src, err := os.ReadFile(committed)
	require.NoError(t, err)
	assert.Equal(t, len(webwire.Types()), strings.Count(string(src), internalDoc), "the committed file's marks")
}

// The committed file is exactly what the generator writes now, so that the
// web app's types are never stale.
func TestCommittedFileIsCurrent(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"-check", committed}, allTypes(), wire.NonNullable(), &stdout, &stderr)
	assert.Equalf(t, 0, code, "%s is stale; run make types from the repository root:\n%s", committed, stderr.String())
}

// -check passes on a file -o just wrote, and fails, naming what differs,
// once a field is added to a type.
func TestCheckFindsAStaleFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "types.gen.ts")
	var before, after []any
	{
		type Probe struct {
			Name string `json:"name"`
		}
		before = []any{Probe{}}
	}
	{
		type Probe struct {
			Name  string `json:"name"`
			Added *int   `json:"added"`
		}
		after = []any{Probe{}}
	}

	var stdout, stderr bytes.Buffer
	require.Equal(t, 0, run([]string{"-o", file}, before, nil, &stdout, &stderr), stderr.String())
	require.Equal(t, 0, run([]string{"-check", file}, before, nil, &stdout, &stderr), stderr.String())
	assert.Contains(t, stdout.String(), "up to date")

	stderr.Reset()
	assert.Equal(t, 1, run([]string{"-check", file}, after, nil, &stdout, &stderr))
	assert.Contains(t, stderr.String(), "out of date")
	assert.Contains(t, stderr.String(), "make types")
	assert.Contains(t, stderr.String(), "+")
	assert.Contains(t, stderr.String(), "  added: number | null;")

	// A missing file fails too.
	stderr.Reset()
	assert.Equal(t, 1, run([]string{"-check", filepath.Join(t.TempDir(), "none.ts")}, before, nil, &stdout, &stderr))
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"-o", "a", "-check", "b"},
		{"-o", "a", "extra"},
		{"-unknown"},
	} {
		var stdout, stderr bytes.Buffer
		assert.Equalf(t, 2, run(args, allTypes(), wire.NonNullable(), &stdout, &stderr), "%q", args)
	}
}

// The union is read from httpx's source, so it holds at least the codes
// the API has always had; a code added there appears without a change here.
func TestErrorCodesComeFromHTTPX(t *testing.T) {
	root, err := moduleRoot()
	require.NoError(t, err)
	codes, err := errorCodes(filepath.Join(root, httpxDir))
	require.NoError(t, err)
	for _, c := range []string{"VALIDATION_ERROR", "UNAUTHORIZED", "NOT_FOUND", "DATABASE_ERROR",
		"UNKNOWN_ERROR", "BUSY", "CONFLICT"} {
		assert.Contains(t, codes, c)
	}
	assert.True(t, slices.IsSorted(codes))

	src, err := os.ReadFile(committed)
	require.NoError(t, err)
	for _, c := range codes {
		assert.Contains(t, string(src), "\n  | "+strconv.Quote(c), "the committed union lacks %s", c)
	}
}

func TestErrorCodesReadsOnlyStringConstants(t *testing.T) {
	write := func(t *testing.T, files map[string]string) string {
		dir := t.TempDir()
		for name, src := range files {
			require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644))
		}
		return dir
	}

	dir := write(t, map[string]string{
		"a.go":      "package x\nconst (\n\tCodeB = \"B\"\n\tCodeA, other = \"A\", 1\n\tcodeHidden = \"H\"\n)\n",
		"b.go":      "package x\nconst CodeC = `C`\nconst CodeA2 = \"A\"\nvar CodeVar = \"V\"\n",
		"c_test.go": "package x\nconst CodeTest = \"T\"\n",
	})
	codes, err := errorCodes(dir)
	require.NoError(t, err)
	assert.Equal(t, []string{"A", "B", "C"}, codes)

	_, err = errorCodes(write(t, map[string]string{"a.go": "package x\nconst CodeX = \"X\" + \"Y\"\n"}))
	assert.ErrorContains(t, err, "CodeX is not a string literal")

	_, err = errorCodes(write(t, map[string]string{"a.go": "package x\nconst Other = \"X\"\n"}))
	assert.ErrorContains(t, err, "no error codes")
}

// wire.NonNullable agrees with the operations: every member an operation
// refuses as null (notNull in internal/ops) is listed, and nothing else.
// Without type information the check is by member name, which suffices
// while no name is refused in one patch type and allowed in another.
func TestNonNullableMatchesTheOperations(t *testing.T) {
	refused := map[string]bool{}
	files, err := filepath.Glob("../../internal/ops/*.go")
	require.NoError(t, err)
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		require.NoError(t, err)
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if id, ok := call.Fun.(*ast.Ident); !ok || id.Name != "notNull" || len(call.Args) != 3 {
				return true
			}
			lit, ok := call.Args[1].(*ast.BasicLit)
			require.Truef(t, ok && lit.Kind == token.STRING, "%s: notNull's field is not a string literal",
				fset.Position(call.Pos()))
			field, err := strconv.Unquote(lit.Value)
			require.NoError(t, err)
			refused[field] = true
			return true
		})
	}
	require.NotEmpty(t, refused, "found no notNull call in internal/ops; has the check moved?")

	listed := map[string]bool{}
	nullable := map[string]bool{}
	for _, v := range wire.Types() {
		rt := reflect.TypeOf(v)
		nn := wire.NonNullable()[rt.Name()]
		for f := range rt.Fields() {
			if _, ok := optionalOf(f.Type); !ok {
				continue
			}
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if slices.Contains(nn, name) {
				listed[name] = true
			} else {
				nullable[name] = true
			}
		}
	}
	assert.Equal(t, refused, listed, "wire.NonNullable and the operations' notNull checks differ")
	for name := range listed {
		assert.Falsef(t, nullable[name], "%s is refused as null in one patch type and allowed in another; "+
			"this test can no longer tell them apart", name)
	}
}

// Each interface has exactly the members encoding/json writes for the Go
// type: a required member always, an optional one only sometimes. This
// holds the generator to the encoder, MarshalJSON methods included. A type
// with a wire.Date member, its own or a member struct's, is encoded with a
// date in it, since the zero Date cannot be encoded.
func TestMembersMatchTheEncoder(t *testing.T) {
	g, err := newGenerator(allTypes(), wire.NonNullable())
	require.NoError(t, err)
	var members func(rt reflect.Type) (required, all map[string]bool)
	members = func(rt reflect.Type) (map[string]bool, map[string]bool) {
		in, err := g.iface(rt)
		require.NoError(t, err)
		required, all := map[string]bool{}, map[string]bool{}
		for _, base := range in.extends {
			r, a := members(g.types[base])
			for k := range r {
				required[k] = true
			}
			for k := range a {
				all[k] = true
			}
		}
		for _, m := range in.members {
			all[m.name] = true
			if !m.optional {
				required[m.name] = true
			}
		}
		return required, all
	}

	day, err := wire.NewDate(2026, 12, 3)
	require.NoError(t, err)
	var dated func(value reflect.Value)
	dated = func(value reflect.Value) {
		for i := range value.NumField() {
			switch f := value.Field(i); {
			case f.Type() == reflect.TypeFor[wire.Date]():
				f.Set(reflect.ValueOf(day))
			case f.Kind() == reflect.Struct && f.CanSet() && g.types[f.Type().Name()] == f.Type():
				dated(f)
			}
		}
	}
	checked := 0
	for _, v := range allTypes() {
		rt := reflect.TypeOf(v)
		value := reflect.New(rt).Elem()
		dated(value)
		data, err := json.Marshal(value.Interface())
		if err != nil {
			t.Logf("%s: not encodable: %v", rt.Name(), err)
			continue
		}
		var m map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(data, &m))
		required, all := members(rt)
		for k := range required {
			assert.Containsf(t, m, k, "%s: the required member %s is not encoded", rt.Name(), k)
		}
		for k := range m {
			assert.Truef(t, all[k], "%s: encoded member %s is not in the interface", rt.Name(), k)
		}
		checked++
	}
	assert.Equal(t, len(allTypes()), checked, "every type is checked")
}

// What the generator cannot map faithfully is an error, never a guess.
func TestGeneratorRefusesWhatItCannotMap(t *testing.T) {
	type Untagged struct{ Name string }
	type NoOmitZero struct {
		P wire.Optional[string] `json:"p"`
	}
	type Bytes struct {
		B []byte `json:"b"`
	}
	type Iface struct {
		X any `json:"x"`
	}
	type Unknown struct {
		U struct{ A int } `json:"u"`
	}
	type Option struct {
		S string `json:"s,string"`
	}
	for _, tc := range []struct {
		v    any
		want string
	}{
		{Untagged{}, "has no json name"},
		{NoOmitZero{}, "without omitzero"},
		{Bytes{}, "byte slice"},
		{Iface{}, "cannot map"},
		{Unknown{}, "is not one of the types"},
		{Option{}, "json option"},
	} {
		_, err := generate([]any{tc.v}, nil, []string{"X"})
		assert.ErrorContainsf(t, err, tc.want, "%T", tc.v)
	}

	_, err := generate(wire.Types(), map[string][]string{"TaskPatch": {"nope"}}, []string{"X"})
	assert.ErrorContains(t, err, "not a member")
	_, err = generate(wire.Types(), map[string][]string{"Nope": {"x"}}, []string{"X"})
	assert.ErrorContains(t, err, "not one of the types")
}

// The output depends on nothing but its inputs: the order of the types
// given does not matter.
func TestOutputIsDeterministic(t *testing.T) {
	codes := []string{"A", "B"}
	a, err := generate(allTypes(), wire.NonNullable(), codes)
	require.NoError(t, err)
	reversed := slices.Clone(allTypes())
	slices.Reverse(reversed)
	b, err := generate(reversed, wire.NonNullable(), codes)
	require.NoError(t, err)
	assert.Equal(t, string(a), string(b))
	assert.True(t, strings.HasPrefix(string(a), "// Code generated"))
}

func TestLineDiff(t *testing.T) {
	assert.Equal(t, "", lineDiff("a\nb\n", "a\nb\n"))
	assert.Equal(t, "+2: x\n", lineDiff("a\nb\n", "a\nx\nb\n"))
	assert.Equal(t, "-2: b\n", lineDiff("a\nb\nc", "a\nc"))
	assert.Equal(t, "-2: b\n+2: y\n", lineDiff("a\nb\nc", "a\ny\nc"))
}
