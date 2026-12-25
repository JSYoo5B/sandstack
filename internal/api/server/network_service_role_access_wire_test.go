package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The service role sees every project's resources, but Neutron keeps the
// checks below to administrators.
//
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/auto_allocate/db.py#L206-L217
func TestNeutronServiceRoleBuildsNoTopologyForAnotherProjectWire(t *testing.T) {
	f := newAutoAllocationFixture(t)
	f.markDefaults(t)
	other := createPolicyProject(t, f.instance, f.admin, "topology-service")
	service := imagePolicyToken(t, f.instance, other, "service")

	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		body := f.send(t, method, autoTopologyPath+f.project, "", service, http.StatusForbidden)

		assert.Contains(t, string(body), "Not authorized.")
	}
	assert.JSONEq(t, `{"routers":[]}`, string(f.send(t, http.MethodGet,
		networkPath+"/v2.0/routers?name=auto_allocated_router", "", f.member, http.StatusOK)))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/securitygroups_db.py#L1209-L1240
func TestNeutronServiceRoleCreatesPortsWithTheOwnersGroupsWire(t *testing.T) {
	f := newAutoAllocationFixture(t)
	other := createPolicyProject(t, f.instance, f.admin, "group-service")
	service := imagePolicyToken(t, f.instance, other, "service")
	network := createPolicyNetworkResource(t, f.instance, networksPath, `{"network":{}}`, f.member)
	group := createPolicyNetworkResource(t, f.instance, networkPath+"/v2.0/security-groups",
		`{"security_group":{"name":"owned"}}`, f.member)
	port := func(project string) string {
		return fmt.Sprintf(`{"port":{"network_id":%q,"project_id":%q,"security_groups":[%q]}}`, network, project, group)
	}

	refused := f.send(t, http.MethodPost, portsPath, port(other), service, http.StatusNotFound)
	f.send(t, http.MethodPost, portsPath, port(f.project), service, http.StatusCreated)
	f.send(t, http.MethodPost, portsPath, port(other), f.admin, http.StatusCreated)

	assert.JSONEq(t, neutronErrorBody("SecurityGroupNotFound",
		"Security group "+group+" does not exist"), string(refused))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/core_extensions/qos.py#L36-L53
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/base.py#L785-L788
func TestNeutronServiceRoleKeepsAnAdministratorsQoSPolicyWire(t *testing.T) {
	f := newAutoAllocationFixture(t)
	service := imagePolicyToken(t, f.instance, f.project, "service")
	policy := createPolicyNetworkResource(t, f.instance, networkPath+"/v2.0/qos/policies",
		`{"policy":{"name":"private"}}`, f.admin)
	network := createPolicyNetworkResource(t, f.instance, networksPath, `{"network":{}}`, f.member)
	port := portsPath + "/" + createPolicyNetworkResource(t, f.instance, portsPath,
		`{"port":{"network_id":"`+network+`"}}`, f.member)
	f.send(t, http.MethodPut, port, `{"port":{"qos_policy_id":"`+policy+`"}}`, f.admin, http.StatusOK)

	refused := f.send(t, http.MethodPut, port, `{"port":{"qos_policy_id":null}}`, service, http.StatusForbidden)
	f.send(t, http.MethodPut, port, `{"port":{"qos_policy_id":null}}`, f.admin, http.StatusOK)

	assert.JSONEq(t, neutronErrorBody("PolicyRemoveAuthorizationError",
		"Failed to remove provided policy "+policy+" because you are not authorized."), string(refused))
}
