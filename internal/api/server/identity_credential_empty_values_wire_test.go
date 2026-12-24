package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/credential/core.py#L146-L183
func TestCredentialKeepsEmptyValues(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	type view struct {
		Credential struct {
			ID        string  `json:"id"`
			Blob      string  `json:"blob"`
			ProjectID *string `json:"project_id"`
		} `json:"credential"`
	}
	status, body := keystoneRequest(t, instance, provider.Token(), http.MethodPost, "/credentials",
		fmt.Sprintf(`{"credential":{"user_id":%q,"type":"cert","blob":"pem","project_id":""}}`, tokenUserID(t, provider)))
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created view
	require.NoError(t, json.Unmarshal(body, &created))
	path := "/credentials/" + created.Credential.ID

	updateStatus, updateBody := keystoneRequest(t, instance, provider.Token(), http.MethodPatch, path,
		`{"credential":{"blob":""}}`)
	readStatus, readBody := keystoneRequest(t, instance, provider.Token(), http.MethodGet, path, "")

	require.NotNil(t, created.Credential.ProjectID, "%s", body)
	assert.Empty(t, *created.Credential.ProjectID)
	assert.Equal(t, http.StatusInternalServerError, updateStatus)
	assert.Contains(t, string(updateBody),
		"An unexpected error prevented the server from fulfilling your request.")
	require.Equal(t, http.StatusOK, readStatus, "%s", readBody)
	var read view
	require.NoError(t, json.Unmarshal(readBody, &read))
	assert.Empty(t, read.Credential.Blob, "the empty blob was stored")
	assert.NotNil(t, read.Credential.ProjectID)
}
