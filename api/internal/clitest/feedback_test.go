package clitest

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli"
)

// gray feedback, through the real server, reaches the fake Sentry ingest
// as a user feedback: the message, the writer's username, and the tags of
// its kind and gray's version.
func TestFeedbackReachesTheIngest(t *testing.T) {
	h := New(t)
	h.Login(t, idptest.NewSub(), "reporter")
	before := len(h.Ingest.Envelopes())

	r := h.Run("feedback", "--idea", "Dark", "mode", "please")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "  ✓ Sent your idea to Gray's owner\n", r.Stdout)
	assert.Empty(t, r.Stderr)

	got := h.Ingest.WaitFor(t, before+1)[before:]
	require.Len(t, got, 1, "one envelope for one report")
	require.Len(t, got[0].Items, 1)
	item := got[0].Items[0]
	assert.Equal(t, "feedback", item.Type())
	payload := item.JSON(t)
	contexts, _ := payload["contexts"].(map[string]any)
	feedback, _ := contexts["feedback"].(map[string]any)
	require.NotNil(t, feedback, "contexts.feedback: %v", payload)
	assert.Equal(t, "Dark mode please", feedback["message"])
	assert.Equal(t, "reporter", feedback["name"], "the writer's username, so that a reply can find them")
	tags, _ := payload["tags"].(map[string]any)
	assert.Equal(t, "idea", tags["kind"])
	assert.Equal(t, "cli", tags["client"])
	assert.Equal(t, "test", tags["cli_version"], "gray's version (Env.Version)")

	// A bug is the default kind.
	r = h.Run("feedback", "The", "picker", "skips", "Sundays")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "  ✓ Sent your bug report to Gray's owner\n", r.Stdout)
	got = h.Ingest.WaitFor(t, before+2)[before+1:]
	require.Len(t, got, 1)
	tags, _ = got[0].Items[0].JSON(t)["tags"].(map[string]any)
	assert.Equal(t, "bug", tags["kind"])
}

// Sentry refusing a report: the server answers not sent, and gray says so,
// exit 1. With --json nothing is printed on success.
func TestFeedbackRefusedByTheIngest(t *testing.T) {
	h := New(t)
	h.Login(t, idptest.NewSub(), "reporter")
	h.Ingest.Answer(http.StatusInternalServerError, nil)
	before := len(h.Ingest.Envelopes())

	r := h.Run("feedback", "--bug", "Nothing", "loads")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Empty(t, r.Stdout)
	assert.Contains(t, r.Stderr, "error: your report was not sent; nothing arrived. Send it again in a moment.\n")
	assert.Len(t, h.Ingest.Envelopes()[before:], 1, "it was sent once, and not again")

	h.Ingest.Answer(http.StatusOK, nil)
	r = h.Run("feedback", "--json", "Nothing", "loads")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Empty(t, r.Stdout, "a 204 has no JSON to print")
	assert.Len(t, h.Ingest.WaitFor(t, before+2)[before:], 2)
}
