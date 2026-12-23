package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/versions.py#L30-L93
func TestUnmatchedComputePathsOfferVersionChoicesWire(t *testing.T) {
	instance := startServer(t, "")

	for _, test := range []struct{ method, path, href string }{
		{http.MethodGet, "/compute/nope", "compute/nope"},
		{http.MethodPost, "/compute/v3/servers/", "compute/v3/servers"},
		{http.MethodDelete, "/compute/v2.2?a=b", "compute/v2.2"},
		{http.MethodGet, "/compute/v2.1x", "compute/v2.1x"},
	} {
		status, headers, body := request(t, instance, test.method, test.path, "",
			map[string]string{"X-Auth-Token": "unknown"})

		require.Equal(t, http.StatusMultipleChoices, status, "%s: %s", test.path, body)
		assert.Empty(t, headers.Get("X-Openstack-Request-Id"))
		assert.JSONEq(t, `{"choices":[{"id":"v2.1","status":"CURRENT",`+
			`"links":[{"rel":"self","href":"`+instance.URL+`/compute/v2.1/`+test.href+`"}],`+
			`"media-types":[{"base":"application/json",`+
			`"type":"application/vnd.openstack.compute+json;version=2.1"}]}]}`, string(body))
	}

	status, _, body := request(t, instance, http.MethodGet, "/compute/v2/servers", "", nil)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
}
