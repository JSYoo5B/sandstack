package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageRepeatedKeysKeepLastValueWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/json"}

	status, _, body := request(t, instance, http.MethodPost, imagePath+"/v2/images",
		`{"disk_format":{"a":"1","a":"2"}}`, auth)

	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.Contains(t, glanceErrorMessage(t, body), "{'a': '2'}")

	status, _, body = request(t, instance, http.MethodPost, imagePath+"/v2/images",
		`{"name":"first","name":"last"}`, auth)

	require.Equal(t, http.StatusCreated, status, "%s", body)
	assert.Contains(t, string(body), `"name":"last"`)
}
