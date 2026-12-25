package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/trunk/rules.py#L67-L111
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/db/utils.py#L172-L191
func TestTrunkHidesParentPortOfAnotherProject(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	other := imagePolicyToken(t, instance, createGrantProject(t, instance, admin, "other", "default"), "member")
	createPort := func(token, networkID string) string {
		return createPolicyNetworkResource(t, instance, portsPath, `{"port":{"network_id":"`+networkID+`"}}`, token)
	}
	createNetwork := func(token string) string {
		return createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, token)
	}
	ownNetwork, otherNetwork := createNetwork(owner), createNetwork(other)
	parent, subport := createPort(owner, ownNetwork), createPort(owner, ownNetwork)
	otherPort := createPort(other, otherNetwork)
	entry := func(portID string) string {
		return `,"sub_ports":[{"port_id":"` + portID + `","segmentation_type":"vlan","segmentation_id":5}]`
	}
	createPolicyNetworkResource(t, instance, trunkPath,
		`{"trunk":{"port_id":"`+parent+`"`+entry(subport)+`}}`, owner)
	missing := neutronErrorBody("PortNotFound", "Port "+parent+" could not be found.")
	taken := neutronErrorBody("TrunkPortInUse", "Port "+subport+" is in use by another trunk.")

	for _, test := range []struct {
		name, body string
		status     int
		refusal    string
	}{
		{"hidden parent", `{"trunk":{"port_id":"` + parent + `"}}`, http.StatusNotFound, missing},
		{"hidden parent as subport", `{"trunk":{"port_id":"` + otherPort + `"` + entry(parent) + `}}`,
			http.StatusNotFound, missing},
		{"hidden subport", `{"trunk":{"port_id":"` + subport + `"}}`, http.StatusConflict, taken},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, http.MethodPost, trunkPath, test.body, other)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, test.refusal, string(body))
		})
	}
}
