package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/auto_allocate/db.py
func TestNeutronAutoAllocatedDualStackForAnotherProjectWire(t *testing.T) {
	f := newAutoAllocationFixture(t)
	f.markDefaults(t)
	f.send(t, http.MethodPost, networkPath+"/v2.0/subnetpools",
		`{"subnetpool":{"name":"default6","prefixes":["2001:db8::/48"],"is_default":true,"shared":true}}`,
		f.admin, http.StatusCreated)

	f.send(t, http.MethodGet, autoTopologyPath+f.project, "", f.admin, http.StatusOK)
	subnets := f.send(t, http.MethodGet, networkPath+"/v2.0/subnets", "", f.member, http.StatusOK)

	assert.Contains(t, string(subnets), `"name":"auto_allocated_subnet_v4"`)
	assert.Contains(t, string(subnets), `"cidr":"2001:db8::/64"`)
	f.send(t, http.MethodDelete, autoTopologyPath+f.project, "", f.admin, http.StatusNoContent)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/auto_allocate/db.py
func TestNeutronAutoAllocatedSubnetPoolQuotaWire(t *testing.T) {
	f := newAutoAllocationFixture(t)
	f.send(t, http.MethodPut, networksPath+"/"+externalNetworkID,
		`{"network":{"is_default":true}}`, f.admin, http.StatusOK)
	createPolicyNetworkResource(t, f.instance, networkPath+"/v2.0/subnetpools",
		`{"subnetpool":{"name":"default4","prefixes":["10.64.0.0/16"],"default_prefixlen":26,`+
			`"is_default":true,"shared":true,"default_quota":1}}`, f.admin)

	body := f.send(t, http.MethodGet, autoTopologyPath+f.project, "", f.member, http.StatusConflict)

	assert.JSONEq(t,
		neutronError("SubnetPoolQuotaExceeded", "Per-project subnet pool prefix quota exceeded."), string(body))
	networks := f.send(t, http.MethodGet, networksPath+"?name=auto_allocated_network", "", f.member, http.StatusOK)
	assert.JSONEq(t, `{"networks":[]}`, string(networks))
}
