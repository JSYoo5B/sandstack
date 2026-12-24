package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Nova allocates the automatic network before it reads the security groups, and
// its cleanup of the failed build only deletes ports.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L1202-L1217
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L946-L956
func TestForeignSecurityGroupFailureKeepsTheAutomaticNetworkWire(t *testing.T) {
	f := newAutoAllocationFixture(t)
	f.send(t, http.MethodDelete, networksPath+"/"+fixtureNetworkID, "", f.member, http.StatusNoContent)
	f.markDefaults(t)
	admin := computeRoleToken(t, f.instance, f.project, "admin")
	groupID := createPolicyNetworkResource(t, f.instance, networkPath+"/v2.0/security-groups",
		`{"security_group":{"name":"foreign"}}`, f.admin)
	automatic := func() string {
		return string(f.send(t, http.MethodGet, networksPath+"?name=auto_allocated_network&fields=name", "",
			f.member, http.StatusOK))
	}
	require.JSONEq(t, `{"networks":[]}`, automatic())

	status, _, body := computeVersionCall(t, f.instance, admin, "2.37", http.MethodPost, "/servers",
		`{"server":{"name":"guest","flavorRef":"1","imageRef":"`+fixtureImageID+
			`","networks":"auto","security_groups":[{"name":"`+groupID+`"}]}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	id := createdServerID(t, body)

	status, _, body = computeVersionCall(t, f.instance, admin, "2.37", http.MethodGet, "/servers/"+id, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Equal(t, `"ERROR"`, string(decodeComputeObject(t, body, "server")["status"]))
	assert.JSONEq(t, `{"networks":[{"name":"auto_allocated_network"}]}`, automatic())
	assert.JSONEq(t, `{"ports":[]}`, string(f.send(t, http.MethodGet, portsPath+"?device_id="+id, "",
		f.member, http.StatusOK)))
}
