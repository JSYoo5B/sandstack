package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/conf/policies/network.py#L196-L206
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/conf/policies/subnet.py#L124-L134
func TestNetworkReadsRequireProjectScopeWire(t *testing.T) {
	f := newL3SchedulerFixture(t)
	create := func(path, body string) string {
		return createPolicyNetworkResource(t, f.instance, path, body, f.admin)
	}
	private := create(networksPath, `{"network":{}}`)
	shared := create(networksPath, `{"network":{"shared":true}}`)
	sharedSubnet := create(subnetsPath,
		`{"subnet":{"network_id":"`+shared+`","cidr":"198.51.100.0/24","ip_version":4}}`)
	outOfScope := map[string]string{
		"domain": issueDomainRoleToken(t, f.instance, "network-domain-admin", adminRoleID),
		"system": issueAdminToken(t, f.instance, `{"scope":"system"}`).ID,
	}

	for scope, token := range outOfScope {
		for collection, path := range map[string]string{"networks": networksPath, "subnets": subnetsPath} {
			status, data := f.send(t, http.MethodGet, path, "", token)
			require.Equal(t, http.StatusOK, status, "%s: %s", scope, data)
			assert.Empty(t, listedIDs(t, []byte(data), collection), "%s %s", scope, collection)
		}
		for path, kind := range map[string]string{
			networksPath + "/" + f.external:         "HTTPNotFound",
			networksPath + "/" + shared:             "HTTPNotFound",
			networksPath + "/" + private:            "HTTPNotFound",
			subnetsPath + "/" + sharedSubnet:        "HTTPNotFound",
			networksPath + "/" + unknownSchedulerID: "NetworkNotFound",
			subnetsPath + "/" + unknownSchedulerID:  "SubnetNotFound",
		} {
			status, data := f.send(t, http.MethodGet, path, "", token)
			require.Equal(t, http.StatusNotFound, status, "%s %s: %s", scope, path, data)
			assertPortNeutronError(t, []byte(data), kind)
		}
	}

	unscoped := unscopedNetworkClient(t, f.instance.URL).Token()
	status, data := f.send(t, http.MethodGet, networksPath, "", unscoped)
	require.Equal(t, http.StatusOK, status, data)
	assert.ElementsMatch(t, []string{f.external, shared}, listedIDs(t, []byte(data), "networks"))
	assert.NotContains(t, data, "provider:network_type")
	status, data = f.send(t, http.MethodGet, subnetsPath+"/"+sharedSubnet, "", unscoped)
	assert.Equal(t, http.StatusOK, status, data)
}
