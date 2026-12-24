package server_test

import (
	"net/http"
	"slices"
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

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L1938-L1960
func TestImageListRepeatedIDUsesLastValueWire(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}

	for query, matched := range map[string]bool{
		"?id=gt:invalid&id=" + fixtureImageID: true,
		"?id=" + fixtureImageID + "&id=other": false,
	} {
		status, _, body := request(t, instance, http.MethodGet, imagesPath+query, "", auth)

		require.Equal(t, http.StatusOK, status, "%s: %s", query, body)
		assert.Equal(t, matched, slices.Contains(listedIDs(t, body, "images"), fixtureImageID), query)
	}
}
