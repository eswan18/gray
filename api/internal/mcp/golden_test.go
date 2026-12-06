package mcp

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// update rewrites the golden files: go test ./internal/mcp/ -run Golden -update.
var update = flag.Bool("update", false, "rewrite the golden files from what the server now answers")

// goldenTools is the tools/list result, exactly, as a model's client
// receives it: every name, title, description, schema and annotation.
const goldenTools = "testdata/tools.golden.json"

// What a model sees is a contract (design 16): the tools/list result is
// the golden file, byte for byte once indented, and changes only when the
// file does, in the same commit, as a diff a reviewer reads like code.
// -update rewrites it.
func TestToolListIsTheGolden(t *testing.T) {
	w := newWorld(t)
	res := w.post(legacy, bothScopes, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	var out struct {
		Result struct {
			Tools json.RawMessage `json:"tools"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(readAll(t, res)), &out))
	require.NotEmpty(t, out.Result.Tools)
	checkGolden(t, goldenTools, indent(t, out.Result.Tools))
	assert.Empty(t, w.calls())
}

// indent is raw indented, in the order it was written, with a final
// newline.
func indent(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, json.Indent(&buf, raw, "", "  "))
	buf.WriteByte('\n')
	return buf.Bytes()
}

// checkGolden compares got with the golden file at path, or rewrites it
// under -update.
func checkGolden(t *testing.T, path string, got []byte) {
	t.Helper()
	if *update {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, got, 0o644))
		return
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "no golden file: run go test ./internal/mcp/ -run Golden -update and read the diff")
	assert.Equal(t, string(want), string(got),
		"what the model sees changed: if that is meant, run go test ./internal/mcp/ -run Golden -update and read the diff")
}
