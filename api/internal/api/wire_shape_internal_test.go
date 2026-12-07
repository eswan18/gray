package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/wire"
)

// A member of the public config that the server has no value for is null,
// never "": every member of a response is present, with null for no value
// (the wire format), and a client takes "" for a value.
func TestPublicConfigSendsNullForWhatIsNotSet(t *testing.T) {
	got, err := json.Marshal(publicConfigOf(config.Config{Env: "test", IDPPublicURL: "https://identity.test"}))
	require.NoError(t, err)
	assert.JSONEq(t, `{"environment":"test","idp_public_url":"https://identity.test",
		"cli_client_id":null,"api_resource_url":null,"feedback":false}`, string(got))

	got, err = json.Marshal(publicConfigOf(config.Config{Env: "test", IDPPublicURL: "https://identity.test",
		CLIClientID: "gray-cli", APIResourceURL: "https://gray.test/api"}))
	require.NoError(t, err)
	assert.JSONEq(t, `{"environment":"test","idp_public_url":"https://identity.test",
		"cli_client_id":"gray-cli","api_resource_url":"https://gray.test/api","feedback":false}`, string(got))
}

// A list with nothing in it is [], never null, whether the slice it is
// given is empty or nil: arrays are never null (the wire format). No
// operation answers nil today; the guard is for the one that will.
func TestAnEmptyListIsAnEmptyArray(t *testing.T) {
	for name, items := range map[string][]wire.Task{"nil": nil, "empty": {}} {
		rec := httptest.NewRecorder()
		require.NoError(t, list(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil), items))
		assert.Equal(t, http.StatusOK, rec.Code, name)
		assert.Equal(t, "[]", strings.TrimSpace(rec.Body.String()), name)
	}
}
