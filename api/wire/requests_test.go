package wire_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// The request types the HTTP API added, and the public configuration, have
// the members their routes document.
func TestHTTPTypesShapes(t *testing.T) {
	b, err := json.Marshal(wire.TaskLabelsRequest{})
	require.NoError(t, err)
	assert.JSONEq(t, `{"label_ids":null}`, string(b), "nil encodes as null, which the server refuses")
	var labels wire.TaskLabelsRequest
	require.NoError(t, json.Unmarshal([]byte(`{"label_ids":[]}`), &labels))
	assert.NotNil(t, labels.LabelIDs, "[] decodes as an empty list, not nil")

	b, err = json.Marshal(wire.FilterValidateRequest{Where: "priority = 1"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"where":"priority = 1"}`, string(b))

	b, err = json.Marshal(wire.PublicConfig{Environment: "prod", IDPPublicURL: "https://id.example"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"environment":"prod","idp_public_url":"https://id.example",
		"cli_client_id":null,"api_resource_url":null}`, string(b))
}
