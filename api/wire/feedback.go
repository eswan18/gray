package wire

// FeedbackCreate is POST /api/v1/feedback: a problem or a wish a person
// sends to Gray's owner (feedback and errors design, 5.2). The server adds
// who sent it and the build, and answers 204 only once Sentry has taken
// it.
type FeedbackCreate struct {
	// Kind is "bug" or "idea".
	Kind string `json:"kind"`
	// Message is the person's text: 1 to 4,000 characters once trimmed.
	Message string `json:"message"`
	// Context is what the client says of where it was sent from.
	Context *FeedbackContext `json:"context,omitzero"`
}

// FeedbackContext is a feedback's context. Each member is optional and
// checked; one the server does not recognise is dropped, never refused.
type FeedbackContext struct {
	// Client is "web" or "cli".
	Client *string `json:"client,omitzero"`
	// Screen is the web app's route pattern, such as "/task/:id".
	Screen *string `json:"screen,omitzero"`
	// Layout is "desktop" or "phone".
	Layout *string `json:"layout,omitzero"`
	// Reference is the error the feedback is about: the reference the web
	// app showed, 32 hexadecimal digits.
	Reference *string `json:"reference,omitzero"`
	// CLIVersion is gray's version, from the command line.
	CLIVersion *string `json:"cli_version,omitzero"`
}
