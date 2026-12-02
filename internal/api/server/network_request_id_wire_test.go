package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAcceptedNeutronIdentitiesReceiveFreshResponseRequestIDs(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	unscoped := unscopedNetworkClient(t, instance.URL)
	seen := make(map[string]bool)
	probe := func(method, path, body, token string, want int) []byte {
		t.Helper()
		status, headers, data := request(t, instance, method, path, body,
			map[string]string{"X-Auth-Token": token, "Content-Type": "application/json"})
		require.Equal(t, want, status, "%s", data)
		values := headers.Values("X-Openstack-Request-Id")
		require.Len(t, values, 1)
		id := values[0]
		require.Regexp(t,
			`^req-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, id)
		assert.False(t, seen[id], "each response has a fresh request ID")
		seen[id] = true
		assert.Empty(t, headers.Values("X-Compute-Request-Id"))
		return data
	}
	detail := networksPath + "/" + fixtureNetworkID
	baseline := probe(http.MethodGet, detail, "", provider.Token(), http.StatusOK)
	for _, path := range []string{
		networksPath, networkPath + "/v2.0/subnets", networkPath + "/v2.0/ports",
		networkPath + "/v2.0/routers", networkPath + "/v2.0/floatingips",
		networkPath + "/v2.0/security-groups", networkPath + "/v2.0/security-group-rules",
		networkPath + "/v2.0/extensions", networkPath + "/v2.0/availability_zones",
		detail + "/tags",
	} {
		probe(http.MethodGet, path, "", provider.Token(), http.StatusOK)
	}
	probe(http.MethodGet, networksPath+"/"+missingNetworkMarker, "", provider.Token(), http.StatusNotFound)
	probe(http.MethodGet, detail+"?unsupported=x", "", provider.Token(), http.StatusBadRequest)
	probe(http.MethodGet, detail, "", second.Token(), http.StatusNotFound)
	probe(http.MethodGet, networkPath+"/v2.0/quotas", "", provider.Token(), http.StatusForbidden)
	probe(http.MethodGet, networksPath+"/"+externalNetworkID, "", unscoped.Token(), http.StatusOK)
	probe(http.MethodGet, detail, "", unscoped.Token(), http.StatusNotFound)
	probe(http.MethodGet, networkPath+"/v2.0/ports", "", unscoped.Token(), http.StatusForbidden)
	probe(http.MethodGet, networkPath+"/v2.0/extensions", "", unscoped.Token(), http.StatusOK)

	createdBody := probe(http.MethodPost, networksPath,
		`{"network":{"name":"request trace"}}`, provider.Token(), http.StatusCreated)
	var created struct {
		Network struct {
			ID string `json:"id"`
		} `json:"network"`
	}
	require.NoError(t, json.Unmarshal(createdBody, &created))
	require.NotEmpty(t, created.Network.ID)
	createdPath := networksPath + "/" + created.Network.ID
	probe(http.MethodPut, createdPath,
		`{"network":{"name":"traced rename"}}`, provider.Token(), http.StatusOK)
	probe(http.MethodDelete, createdPath, "", provider.Token(), http.StatusNoContent)
	probe(http.MethodGet, createdPath, "", provider.Token(), http.StatusNotFound)

	status, _, body := request(t, instance, http.MethodPut, unavailableNetworkDetailControl, "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	probe(http.MethodGet, detail, "", provider.Token(), http.StatusServiceUnavailable)
	recovered := probe(http.MethodGet, detail, "", provider.Token(), http.StatusOK)
	assert.JSONEq(t, string(baseline), string(recovered))
}
