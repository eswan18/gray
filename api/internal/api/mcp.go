package api

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/mcp"
)

// newMCP builds the MCP server's handler (MCP design 5.2), from what it
// needs of sign-in and of the request slots, which internal/mcp does not
// import: the request's verified claims, its Gray user, the slots the User
// routes take, and the step-up challenge. It makes no call to anything.
func (s *server) newMCP(cfg config.Config) http.Handler {
	if resource, on := cfg.MCPResource(); on {
		s.mcpResource, s.mcpIssuer = resource, cfg.IDPPublicURL
	}
	metadata := auth.MCPMetadataURL(cfg.AppBaseURL)
	return mcp.NewHandler(mcp.Options{
		Ops: s.ops,
		Claims: func(ctx context.Context) (mcp.Claims, bool) {
			c, ok := auth.MCPClaimsFrom(ctx)
			return mcp.Claims{Sub: c.Sub, ClientID: c.ClientID, Scopes: c.Scopes}, ok
		},
		User:  func(ctx context.Context) (uuid.UUID, error) { return s.auth.MCPUser(ctx) },
		Slots: s.requests,
		InsufficientScope: func(scopes string) string {
			return auth.MCPChallenge("insufficient_scope", scopes, metadata)
		},
		Version: s.version,
	})
}

// mcp is POST /mcp, behind its access's chain (routes.go).
func (s *server) mcp() http.Handler { return s.mcpHandler }

// mcpMetadata is GET /.well-known/oauth-protected-resource/mcp: the MCP
// server's protected-resource metadata, or the JSON 404 while MCP is off.
func (s *server) mcpMetadata() http.Handler { return mcp.Metadata(s.mcpResource, s.mcpIssuer) }
