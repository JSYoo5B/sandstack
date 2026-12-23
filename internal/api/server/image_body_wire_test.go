package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/common/wsgi.py#L411-L426
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/image_members.py
func TestImageRequestBodyRefusalWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/json"}
	images := imagePath + "/v2/images"
	status, _, body := request(t, instance, http.MethodPost, images, `{"name":"shared","visibility":"shared"}`, auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	members := images + "/" + created.ID + "/members"

	const form = `Expected a member in the form: {"member": "image_id"}`
	for _, test := range []struct {
		method, path, body, message string
	}{
		{http.MethodPost, images, "", "Body expected in request."},
		{http.MethodPost, images, `{`, "Malformed JSON in request body."},
		{http.MethodPost, images, `"name"`, "Unexpected body type. Expected list/dict."},
		{http.MethodPost, members, "", "Body expected in request."},
		{http.MethodPost, members, `{`, "Malformed JSON in request body."},
		{http.MethodPost, members, `null`, "Unexpected body type. Expected list/dict."},
		{http.MethodPost, members, `[]`, form},
		{http.MethodPost, members, `{}`, "Member to be added not specified"},
		{http.MethodPost, members, `{"member":""}`, "Member can't be empty"},
		{http.MethodPost, members, `{"member":null}`, "Member can't be empty"},
		{http.MethodPost, members, `{"member":7}`, form},
		{http.MethodPut, members + "/absent", `[]`, `Expected a status in the form: {"status": "status"}`},
		{http.MethodPut, members + "/absent", `{}`, "Status not specified"},
	} {
		status, _, body := request(t, instance, test.method, test.path, test.body, auth)

		require.Equal(t, http.StatusBadRequest, status, "%s %q: %s", test.method, test.body, body)
		assert.Equal(t, test.message, glanceErrorMessage(t, body), "%s %q", test.method, test.body)
	}
}
