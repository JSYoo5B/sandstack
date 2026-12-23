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
		{http.MethodPut, members + "/absent", `[]`, `Expected a status in the form: {"status": "status"}`},
		{http.MethodPut, members + "/absent", `{}`, "Status not specified"},
	} {
		status, _, body := request(t, instance, test.method, test.path, test.body, auth)

		require.Equal(t, http.StatusBadRequest, status, "%s %q: %s", test.method, test.body, body)
		assert.Equal(t, test.message, glanceErrorMessage(t, body), "%s %q", test.method, test.body)
	}
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/domain/__init__.py#L227-L247
func TestImageRequestBodyOutcomeWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "text/plain"}
	images := imagePath + "/v2/images"

	status, _, body := request(t, instance, http.MethodPost, images,
		`{"visibility":"shared","min_disk":2.0,"min_ram":3}`, auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		ID      string `json:"id"`
		MinDisk int    `json:"min_disk"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	assert.Equal(t, 2, created.MinDisk)

	for _, test := range []struct {
		body    string
		status  int
		message string
	}{
		{`[]`, http.StatusInternalServerError, "The server has either erred"},
		{`["stores","self"]`, http.StatusForbidden, "Attribute 'self' is read-only."},
		{`{"min_disk":-1}`, http.StatusBadRequest,
			"Invalid value '-1' for parameter 'min_disk': Cannot be a negative value"},
		{`{"min_ram":-2.0}`, http.StatusBadRequest,
			"Invalid value '-2.0' for parameter 'min_ram': Cannot be a negative value"},
		{`{"min_ram":1.5}`, http.StatusBadRequest, "1.5 is not of type 'integer'"},
	} {
		status, _, body := request(t, instance, http.MethodPost, images, test.body, auth)

		assert.Equal(t, test.status, status, "%s: %s", test.body, body)
		assert.Contains(t, glanceErrorMessage(t, body), test.message, test.body)
	}

	for _, body := range []string{
		`[]`, `{"method":null}`, `{"method":"glance-direct"}`, `{"method":["name"]}`,
	} {
		status, _, response := request(t, instance, http.MethodPost, images+"/"+created.ID+"/import", body, auth)

		assert.Equal(t, http.StatusInternalServerError, status, "%s: %s", body, response)
	}

	members := images + "/" + created.ID + "/members"
	for _, test := range []struct{ body, echo, stored string }{
		{`{"member":7}`, `7`, "7"},
		{`{"member":true}`, `true`, "1"},
	} {
		status, _, response := request(t, instance, http.MethodPost, members, test.body, auth)

		require.Equal(t, http.StatusOK, status, "%s: %s", test.body, response)
		var member map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(response, &member))
		assert.JSONEq(t, test.echo, string(member["member_id"]))

		status, _, response = request(t, instance, http.MethodGet, members+"/"+test.stored, "", auth)
		assert.Equal(t, http.StatusOK, status, "%s", response)
	}
	for _, body := range []string{`{"member":["a"]}`, `{"member":{"a":1}}`} {
		status, _, response := request(t, instance, http.MethodPost, members, body, auth)

		assert.Equal(t, http.StatusInternalServerError, status, "%s: %s", body, response)
	}
}
