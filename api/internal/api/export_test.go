package api

import (
	"net/http"
	"testing"
)

// WriteDist is writeDist, for the tests outside the package: a built app in
// a temporary directory.
func WriteDist(t *testing.T) string {
	t.Helper()
	return writeDist(t)
}

// DistIndex is the index.html WriteDist writes.
const DistIndex = distIndex

// AccountMeta is accountMeta, the page's element for the account tag,
// empty.
const AccountMeta = accountMeta

// MCPHandler puts h where the MCP server sits, behind its route's chain:
// what the tests outside the package use to see what reaches it.
func MCPHandler(h http.Handler) Option {
	return func(s *server) { s.mcpHandler = h }
}
