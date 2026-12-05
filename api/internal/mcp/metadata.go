package mcp

import (
	"net/http"

	"github.com/eswan18/gray/api/internal/httpx"
)

// MetadataPath is where the protected-resource metadata of /mcp is served
// (RFC 9728: the well-known prefix inserted before the resource's path).
const MetadataPath = "/.well-known/oauth-protected-resource/mcp"

// The scopes the metadata names, both, in the order a challenge names them.
var metadataScopes = []string{scopeRead, scopeWrite}

// metadata is the protected-resource metadata document (design 6.2).
type metadata struct {
	Resource               string   `json:"resource"`
	AuthorizationServers   []string `json:"authorization_servers"`
	ScopesSupported        []string `json:"scopes_supported"`
	BearerMethodsSupported []string `json:"bearer_methods_supported"`
	ResourceName           string   `json:"resource_name"`
}

// Metadata serves the protected-resource metadata, to anyone, with no
// database work: where an MCP client learns which authorization server
// issues the tokens /mcp accepts, and for what resource. resource and
// issuer go out exactly as configured (config.Load normalises both, the
// issuer as tokens' iss is compared): a token's aud and iss are compared
// with them exactly. With MCP off, resource is "", and it is the JSON 404.
func Metadata(resource, issuer string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if resource == "" {
			httpx.WriteError(w, r, httpx.NotFound())
			return
		}
		httpx.WriteJSON(w, http.StatusOK, metadata{
			Resource:               resource,
			AuthorizationServers:   []string{issuer},
			ScopesSupported:        metadataScopes,
			BearerMethodsSupported: []string{"header"},
			ResourceName:           "Gray Tasks",
		})
	})
}
