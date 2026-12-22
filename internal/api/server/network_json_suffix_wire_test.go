package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNetworkJSONSuffixWire(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}

	cases := []struct {
		name, method, path, body string
		status                   int
	}{
		{"list", http.MethodGet, "/network/v2.0/networks", "", 200},
		{"create", http.MethodPost, "/network/v2.0/networks", `{"network":{"name":"suffix"}}`, 201},
		{"missing", http.MethodGet, "/network/v2.0/networks/00000000-0000-0000-0000-000000000000", "", 404},
		{"unknown collection", http.MethodGet, "/network/v2.0/nope", "", 404},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			status, _, body := request(t, instance, testCase.method, testCase.path+".json", testCase.body, auth)

			assert.Equal(t, testCase.status, status, "%s", body)
			assert.True(t, json.Valid(body), "%s", body)
		})
	}

	status, _, body := request(t, instance, http.MethodGet, "/network/v2.0/networks.json?limit=1", "", auth)

	require.Equal(t, http.StatusOK, status, "%s", body)
	var page struct {
		Links []struct {
			Href string `json:"href"`
		} `json:"networks_links"`
	}
	require.NoError(t, json.Unmarshal(body, &page))
	require.NotEmpty(t, page.Links)
	assert.Contains(t, page.Links[0].Href, "/network/v2.0/networks.json?")

	status, _, _ = request(t, instance, http.MethodGet, "/compute/v2.1/servers.json", "", auth)
	assert.Equal(t, http.StatusNotFound, status)
}
