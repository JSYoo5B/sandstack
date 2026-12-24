package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A trunk is revised when its status changes, not when a subport does.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/trunk/plugin.py#L248-L457
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/trunk/models.py#L55-L81
func TestTrunkRevisesWithItsStatusWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	port := func(vnicType string) string {
		return createPolicyNetworkResource(t, instance, portsPath,
			`{"port":{"network_id":"`+fixtureNetworkID+`","binding:vnic_type":"`+vnicType+`"}}`, admin)
	}
	subPort := func(id, segment string) string {
		return `{"port_id":"` + id + `","segmentation_type":"vlan","segmentation_id":` + segment + `}`
	}
	revision := func(method, path, body string, status int) int {
		got, data := networkPolicySend(t, instance, method, path, body, admin)
		require.Equal(t, status, got, "%s", data)
		var response struct {
			RevisionNumber *int `json:"revision_number"`
			Trunk          struct {
				RevisionNumber int `json:"revision_number"`
			} `json:"trunk"`
		}
		require.NoError(t, json.Unmarshal(data, &response), "%s", data)
		if response.RevisionNumber != nil {
			return *response.RevisionNumber
		}
		return response.Trunk.RevisionNumber
	}

	for _, test := range []struct {
		name, vnicType string
		expected       []int
	}{
		{"handled by OVN", "normal", []int{1, 2, 3, 4, 5}},
		{"left to hardware", "direct", []int{0, 0, 0, 0, 0}},
	} {
		t.Run(test.name, func(t *testing.T) {
			first, second := port("normal"), port("normal")
			trunk := createPolicyNetworkResource(t, instance, trunkPath, `{"trunk":{"port_id":"`+
				port(test.vnicType)+`","sub_ports":[`+subPort(first, "100")+`]}}`, admin)
			path := trunkPath + "/" + trunk

			created := revision(http.MethodGet, path, "", http.StatusOK)
			added := revision(http.MethodPut, path+"/add_subports",
				`{"sub_ports":[`+subPort(second, "101")+`]}`, http.StatusOK)
			afterAdd := revision(http.MethodGet, path, "", http.StatusOK)
			removed := revision(http.MethodPut, path+"/remove_subports",
				`{"sub_ports":[{"port_id":"`+first+`"}]}`, http.StatusOK)
			afterRemove := revision(http.MethodGet, path, "", http.StatusOK)

			assert.Equal(t, test.expected, []int{created, added, afterAdd, removed, afterRemove})
		})
	}
}
