package mcptest

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// modernBody is a 2026-07-28 request, with the per-request _meta that
// revision carries in place of initialize.
func modernBody(method string, params map[string]any) string {
	if params == nil {
		params = map[string]any{}
	}
	params["_meta"] = map[string]any{
		"io.modelcontextprotocol/protocolVersion":    Modern,
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "mcptest", "version": "1"},
	}
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	return string(b)
}

// What every answer of the route table carries (internal/httpx): the API's
// security headers and no-store.
var routeHeaders = map[string]string{
	"Cache-Control":                "no-store",
	"X-Content-Type-Options":       "nosniff",
	"X-Frame-Options":              "DENY",
	"Referrer-Policy":              "no-referrer",
	"Content-Security-Policy":      "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'",
	"Cross-Origin-Resource-Policy": "same-origin",
}

// The SDK sets headers of its own on every answer it writes; none of the
// route table's may be lost to it. A successful tools/list and tools/call,
// in both revisions, are no-store, as every /mcp answer is, with every
// security header and a request id.
func TestSuccessfulAnswersKeepTheRoutesHeaders(t *testing.T) {
	h := New(t)
	p := h.NewPerson("gray:read gray:write")
	auth := "Bearer " + p.Token
	for name, req := range map[string][]string{
		"tools/list, 2025-11-25": {`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, "MCP-Protocol-Version", Legacy},
		"tools/call, 2025-11-25": {`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_projects","arguments":{}}}`,
			"MCP-Protocol-Version", Legacy},
		"tools/list, 2026-07-28": {modernBody("tools/list", nil), "MCP-Protocol-Version", Modern, "Mcp-Method", "tools/list"},
		"tools/call, 2026-07-28": {modernBody("tools/call", map[string]any{"name": "list_projects", "arguments": map[string]any{}}),
			"MCP-Protocol-Version", Modern, "Mcp-Method", "tools/call", "Mcp-Name", "list_projects"},
	} {
		t.Run(name, func(t *testing.T) {
			res, body := h.Post(req[0], append([]string{"Authorization", auth}, req[1:]...)...)
			assert.Equal(t, http.StatusOK, res.StatusCode, body)
			for header, want := range routeHeaders {
				assert.Equal(t, []string{want}, res.Header.Values(header), header)
			}
			assert.NotEmpty(t, res.Header.Get("X-Request-Id"))
		})
	}
}
