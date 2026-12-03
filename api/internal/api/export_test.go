package api

import "testing"

// WriteDist is writeDist, for the tests outside the package: a built app in
// a temporary directory.
func WriteDist(t *testing.T) string {
	t.Helper()
	return writeDist(t)
}

// DistIndex is the index.html WriteDist writes.
const DistIndex = distIndex
