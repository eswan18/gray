package golden

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recorder is a testing.TB that records failures instead of failing.
type recorder struct {
	testing.TB
	failures []string
	fatal    bool
}

func (r *recorder) Helper() {}

func (r *recorder) Errorf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

func (r *recorder) Fatalf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
	r.fatal = true
}

func TestCheck(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.MkdirAll(filepath.Join("testdata", "TestX"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join("testdata", "TestX", "row.golden"), []byte("hello\n"), 0o644))

	t.Run("equal", func(t *testing.T) {
		r := &recorder{TB: t}
		Check(r, "TestX/row", []byte("hello\n"))
		assert.Empty(t, r.failures)
	})

	t.Run("different", func(t *testing.T) {
		r := &recorder{TB: t}
		Check(r, "TestX/row", []byte("goodbye\n"))
		require.Len(t, r.failures, 1)
		assert.Contains(t, r.failures[0], filepath.Join("testdata", "TestX", "row.golden"))
		assert.Contains(t, r.failures[0], "goodbye")
		assert.Contains(t, r.failures[0], "hello")
	})

	t.Run("missing", func(t *testing.T) {
		r := &recorder{TB: t}
		Check(r, "TestX/missing", []byte("x"))
		require.Len(t, r.failures, 1)
		assert.True(t, r.fatal)
		assert.Contains(t, r.failures[0], "-update")
	})

	t.Run("-update rewrites the file", func(t *testing.T) {
		*update = true
		defer func() { *update = false }()
		r := &recorder{TB: t}
		Check(r, "TestY/new", []byte("fresh\n"))
		assert.Empty(t, r.failures)
		got, err := os.ReadFile(filepath.Join("testdata", "TestY", "new.golden"))
		require.NoError(t, err)
		assert.Equal(t, "fresh\n", string(got))
	})
}
