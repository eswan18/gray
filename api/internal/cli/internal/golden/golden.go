// Package golden compares a test's output with a file kept beside the test,
// testdata/<name>.golden, and rewrites the file when the tests run with
// -update. A changed golden file is reviewed in the diff like code. Only
// tests import this package; the gray binary never links it
// (TestCLIDependencyGraph).
package golden

import (
	"bytes"
	"errors"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files under testdata/ with the output the tests produce")

// Check compares got with testdata/<name>.golden, relative to the test's
// package directory. Under -update it writes got to the file instead.
func Check(t testing.TB, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", filepath.FromSlash(name)+".golden")
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("golden: creating the directory of %s: %v", path, err)
			return
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatalf("golden: writing %s: %v", path, err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("golden: %s does not exist; run the test with -update to create it", path)
		return
	}
	if err != nil {
		t.Fatalf("golden: reading %s: %v", path, err)
		return
	}
	if !bytes.Equal(got, want) {
		t.Errorf("golden: the output differs from %s (run with -update to accept it)\n--- want\n%s\n--- got\n%s", path, want, got)
	}
}
