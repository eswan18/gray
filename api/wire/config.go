package wire

// PublicConfig is GET /api/v1/config, which needs no sign-in: what a client
// needs to start one (design section 7.2, CLI design section 11). None of
// it is secret.
type PublicConfig struct {
	// Environment is the server's ENV, such as prod or staging.
	Environment string `json:"environment"`
	// IDPPublicURL is identity's address as browsers see it, where a
	// sign-in starts.
	IDPPublicURL string `json:"idp_public_url"`
	// CLIClientID is the command-line client's id at identity, or null when
	// the server has none configured.
	CLIClientID *string `json:"cli_client_id"`
	// APIResourceURL is the audience bearer tokens must carry, the resource
	// to ask identity for, or null when the server takes no bearer tokens.
	APIResourceURL *string `json:"api_resource_url"`
	// Feedback is true when the server sends feedback and error reports
	// on (it has a Sentry DSN): POST /api/v1/feedback answers 503
	// otherwise, and the web app hides "Report a problem".
	Feedback bool `json:"feedback"`
}
