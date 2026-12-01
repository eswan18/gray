package filter

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/eswan18/gray/api/internal/filter/pgparse"
)

// nodeKinds returns every kind of node the parser library defines, by
// name, with its message's descriptor.
func nodeKinds(t *testing.T) map[string]protoreflect.FieldDescriptor {
	t.Helper()
	oneof := (&pgparse.Node{}).ProtoReflect().Descriptor().Oneofs().ByName("node")
	require.NotNil(t, oneof)
	kinds := map[string]protoreflect.FieldDescriptor{}
	for i := range oneof.Fields().Len() {
		fd := oneof.Fields().Get(i)
		kinds[string(fd.Message().Name())] = fd
	}
	require.Greater(t, len(kinds), 200, "the library defines a few hundred node kinds")
	return kinds
}

// emptyNode returns a node of the given kind with nothing else set.
func emptyNode(fd protoreflect.FieldDescriptor) *pgparse.Node {
	n := &pgparse.Node{}
	m := n.ProtoReflect()
	m.Set(fd, protoreflect.ValueOfMessage(m.NewField(fd).Message()))
	return n
}

func requireNotAllowed(t *testing.T, err error, msgAndArgs ...any) *Error {
	t.Helper()
	require.Error(t, err, msgAndArgs...)
	var fe *Error
	require.True(t, errors.As(err, &fe), "want a *Error, got %T: %v", err, err)
	assert.Equal(t, KindNotAllowed, fe.Kind, msgAndArgs...)
	return fe
}

// Every kind of node the library defines is refused as an expression,
// whether or not this package mentions it, unless it is on the list. Of
// the kinds on the list, only an empty ARRAY[] is complete with nothing
// set; the others refuse their empty form too.
func TestEveryNodeKindIsRefusedUnlessAllowed(t *testing.T) {
	for kind, fd := range nodeKinds(t) {
		n := emptyNode(fd)
		require.Equal(t, kind, pgparse.Kind(n))
		c := &checker{}
		err := c.expr(n)
		if kind == "A_ArrayExpr" {
			assert.NoError(t, err)
			continue
		}
		fe := requireNotAllowed(t, err, "kind %s", kind)
		if !exprKinds[kind] {
			assert.NotEmpty(t, fe.Message)
		}
	}
	// And a nil or empty node.
	requireNotAllowed(t, (&checker{}).expr(nil))
	requireNotAllowed(t, (&checker{}).expr(&pgparse.Node{}))
}

// The allowlist names only kinds and fields that exist, so a typo cannot
// silently refuse, or mean something else.
func TestAllowlistNamesRealKindsAndFields(t *testing.T) {
	kinds := nodeKinds(t)
	for kind, fields := range nodeFields {
		fd, ok := kinds[kind]
		require.True(t, ok, "no node kind %q", kind)
		for _, f := range fields {
			assert.NotNil(t, fd.Message().Fields().ByName(protoreflect.Name(f)), "%s has no field %q", kind, f)
		}
	}
	for kind := range exprKinds {
		assert.Contains(t, nodeFields, kind, "expression kind %s has no fields listed", kind)
	}
	typeName := kinds["TypeCast"].Message().Fields().ByName("type_name").Message()
	require.NotNil(t, typeName)
	for _, f := range typeNameFields {
		assert.NotNil(t, typeName.Fields().ByName(protoreflect.Name(f)), "TypeName has no field %q", f)
	}
}

// parsed returns the tree of expr, which must parse.
func parsed(t *testing.T, expr string) *pgparse.Node {
	t.Helper()
	n, err := pgparse.ParseWhere(expr)
	require.NoError(t, err)
	return n
}

// inner returns the message n holds, for a test to change.
func innerOf(n *pgparse.Node) protoreflect.Message {
	m := n.ProtoReflect()
	return m.Get(m.WhichOneof(m.Descriptor().Oneofs().ByName("node"))).Message()
}

func setField(t *testing.T, m protoreflect.Message, name string, v protoreflect.Value) {
	t.Helper()
	fd := m.Descriptor().Fields().ByName(protoreflect.Name(name))
	require.NotNil(t, fd, "no field %q", name)
	m.Set(fd, v)
}

// A field the parser never sets, or one a later version of the library
// adds, is refused on every allowed kind: the walker checks fields against
// a list, not just kinds.
func TestUnlistedFieldsAreRefused(t *testing.T) {
	check := func(t *testing.T, n *pgparse.Node) {
		t.Helper()
		total, _, err := measure(n)
		require.NoError(t, err)
		c := &checker{}
		err = c.expr(n)
		if err == nil {
			err = c.consumedAll(total)
		}
		requireNotAllowed(t, err)
	}
	t.Run("an expression in an unlisted field", func(t *testing.T) {
		n := parsed(t, `true AND true`)
		setField(t, innerOf(n), "xpr", protoreflect.ValueOfMessage(parsed(t, `pg_sleep(1)`).ProtoReflect()))
		check(t, n)
	})
	t.Run("an unlisted flag", func(t *testing.T) {
		n := parsed(t, `title IS NULL`)
		setField(t, innerOf(n), "argisrow", protoreflect.ValueOfBool(true))
		check(t, n)
	})
	t.Run("an unlisted scalar", func(t *testing.T) {
		n := parsed(t, `CASE WHEN true THEN 1 END = 1`)
		setField(t, innerOf(n.GetAExpr().GetLexpr()), "casetype", protoreflect.ValueOfUint32(16))
		check(t, n)
	})
	t.Run("a TypeName field", func(t *testing.T) {
		n := parsed(t, `title::text = 'x'`)
		tn := n.GetAExpr().GetLexpr().GetTypeCast().GetTypeName().ProtoReflect()
		setField(t, tn, "setof", protoreflect.ValueOfBool(true))
		check(t, n)
	})
	t.Run("a TypeName with an OID", func(t *testing.T) {
		n := parsed(t, `title::text = 'x'`)
		tn := n.GetAExpr().GetLexpr().GetTypeCast().GetTypeName().ProtoReflect()
		setField(t, tn, "type_oid", protoreflect.ValueOfUint32(2205))
		check(t, n)
	})
	t.Run("unknown fields", func(t *testing.T) {
		n := parsed(t, `title = 'x'`)
		innerOf(n.GetAExpr().GetLexpr()).SetUnknown(protoreflect.RawFields{0xf8, 0x01, 0x01})
		check(t, n)
	})
	t.Run("unknown fields on a TypeName", func(t *testing.T) {
		n := parsed(t, `title::text = 'x'`)
		n.GetAExpr().GetLexpr().GetTypeCast().GetTypeName().ProtoReflect().SetUnknown(protoreflect.RawFields{0xf8, 0x01, 0x01})
		check(t, n)
	})
	t.Run("a second column name part", func(t *testing.T) {
		n := parsed(t, `title = 'x'`)
		col := n.GetAExpr().GetLexpr().GetColumnRef()
		col.Fields = append(col.Fields, col.Fields[0])
		check(t, n)
	})
}

// The walker accounts for every node beneath the root: if it skipped one,
// consumedAll would refuse the tree.
func TestConsumedAllCountsEveryNode(t *testing.T) {
	for _, expr := range []string{
		`due_date < CURRENT_DATE + 7`,
		`CASE priority WHEN 1 THEN labels[1] ELSE NULLIF(title, '') END = 'x'`,
		`'{a}'::text[] && labels AND priority IN (1, 2) AND priority BETWEEN 1 AND 2`,
		`trim(both 'x' FROM title) = lower(coalesce(project, ''))`,
	} {
		n := parsed(t, expr)
		total, _, err := measure(n)
		require.NoError(t, err)
		c := &checker{}
		require.NoError(t, c.expr(n))
		assert.Equal(t, total, c.nodes, expr)
		require.NoError(t, c.consumedAll(total))
		requireNotAllowed(t, c.consumedAll(total+1))
	}
}
