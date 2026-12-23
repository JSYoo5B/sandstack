package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShareControls(t *testing.T) {
	instance := startServer(t, "")
	control := func(method, path, body string, headers map[string]string) (int, []byte) {
		status, _, response := request(t, instance, method, path, body, headers)
		return status, response
	}
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	const path = "/_sandstack/shares/0b6f6a51-6c4e-4f43-9f0a-1f2a3b4c5d01"

	unauthorized, _ := control(http.MethodPut, path, "", nil)
	unknown, _ := control(http.MethodPut, path, `{"size":1}`, admin)
	badID, _ := control(http.MethodPut, "/_sandstack/shares/share", "", admin)
	created, _ := control(http.MethodPut, path, "", admin)
	shownStatus, shown := control(http.MethodGet, path, "", admin)
	reset, _ := control(http.MethodPost, "/_sandstack/reset", "", admin)
	gone, _ := control(http.MethodGet, path, "", admin)

	assert.Equal(t, http.StatusUnauthorized, unauthorized)
	assert.Equal(t, http.StatusBadRequest, unknown)
	assert.Equal(t, http.StatusBadRequest, badID)
	assert.Equal(t, http.StatusNoContent, created)
	require.Equal(t, http.StatusOK, shownStatus)
	var body map[string]map[string]any
	require.NoError(t, json.Unmarshal(shown, &body))
	assert.Equal(t, "available", body["share"]["status"])
	assert.Equal(t, "NFS", body["share"]["share_proto"])
	assert.Equal(t, []any{}, body["share"]["access_rules"])
	assert.Equal(t, http.StatusNoContent, reset)
	assert.Equal(t, http.StatusNotFound, gone)
}
