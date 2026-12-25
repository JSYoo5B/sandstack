package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/db/model_query.py#L134-L156
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/attributes.py#L239-L274
func TestNeutronUnscopedTokenFollowsProjectRulesWire(t *testing.T) {
	f := newL3SchedulerFixture(t)
	clearNetworkDefaults(t, f.instance)
	create := func(path, body string) string {
		return createPolicyNetworkResource(t, f.instance, path, body, f.admin)
	}
	const (
		groups = "/network/v2.0/security-groups"
		quotas = "/network/v2.0/quotas"
		auto   = "/network/v2.0/auto-allocated-topology/None"
	)
	shared := create(networksPath, `{"network":{"shared":true}}`)
	subnet := create(subnetsPath,
		`{"subnet":{"network_id":"`+shared+`","ip_version":4,"cidr":"10.30.0.0/24"}}`)
	client := unscopedNetworkClient(t, f.instance.URL)
	unscoped := client.Token()

	status, data := f.send(t, http.MethodGet, networksPath+"/"+shared, "", unscoped)
	assert.Equal(t, http.StatusOK, status, "%s", data)
	assert.Contains(t, data, subnet)
	status, data = f.send(t, http.MethodGet, groups, "", unscoped)
	assert.Equal(t, http.StatusOK, status, "%s", data)
	assert.JSONEq(t, `{"security_groups":[]}`, data)
	for _, request := range []struct {
		method, path, body string
		status             int
	}{
		{http.MethodDelete, networksPath + "/" + shared, "", http.StatusForbidden},
		{http.MethodPost, networksPath, `{"network":{"project_id":"other"}}`, http.StatusBadRequest},
		{http.MethodPost, networksPath, `{"network":{"unknown":1}}`, http.StatusBadRequest},
		{http.MethodGet, quotas, "", http.StatusForbidden},
		{http.MethodGet, quotas + "/None", "", http.StatusForbidden},
		{http.MethodGet, quotas + "/project", "", http.StatusBadRequest},
		{http.MethodGet, auto, "", http.StatusConflict},
		{http.MethodDelete, auto, "", http.StatusConflict},
	} {
		status, data = f.send(t, request.method, request.path, request.body, unscoped)
		assert.Equal(t, request.status, status, "%s %s: %s", request.method, request.path, data)
	}

	status, data = f.send(t, http.MethodGet, groups, "", f.admin)
	require.Equal(t, http.StatusOK, status, "%s", data)
	var listed struct {
		Groups []struct {
			ProjectID string `json:"project_id"`
		} `json:"security_groups"`
	}
	require.NoError(t, json.Unmarshal([]byte(data), &listed))
	for _, group := range listed.Groups {
		assert.NotContains(t, group.ProjectID, "unscoped")
	}

	pages, err := ports.List(client, ports.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)
	found, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	assert.Empty(t, found)
}
