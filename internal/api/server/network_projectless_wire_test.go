package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/pecan_wsgi/hooks/policy_enforcement.py#L154-L221
func TestNetworkResourcesAreHiddenFromDomainAndSystemTokensWire(t *testing.T) {
	f := newL3SchedulerFixture(t)
	create := func(path, body string) string {
		return createPolicyNetworkResource(t, f.instance, path, body, f.admin)
	}
	const (
		routers = "/network/v2.0/routers"
		groups  = "/network/v2.0/security-groups"
		pools   = "/network/v2.0/subnetpools"
	)
	network := create(networksPath, `{"network":{}}`)
	router := create(routers, `{"router":{}}`)
	group := create(groups, `{"security_group":{"name":"hidden"}}`)
	pool := create(pools, `{"subnetpool":{"name":"hidden","prefixes":["10.20.0.0/16"]}}`)
	system := issueAdminToken(t, f.instance, `{"scope":"system"}`).ID
	outOfScope := map[string]string{
		"domain": issueDomainRoleToken(t, f.instance, "projectless-domain-admin", adminRoleID),
		"system": system,
	}
	unscoped := unscopedNetworkClient(t, f.instance.URL).Token()
	items := []string{routers + "/" + router, groups + "/" + group, pools + "/" + pool}

	for scope, token := range outOfScope {
		for collection, path := range map[string]string{
			"routers": routers, "security_groups": groups, "subnetpools": pools,
			"ports": "/network/v2.0/ports", "floatingips": "/network/v2.0/floatingips",
			"agents": "/network/v2.0/agents", "availability_zones": "/network/v2.0/availability_zones",
		} {
			status, data := f.send(t, http.MethodGet, path, "", token)
			require.Equal(t, http.StatusOK, status, "%s %s: %s", scope, path, data)
			assert.JSONEq(t, `{"`+collection+`":[]}`, data, "%s %s", scope, path)
		}
		for _, path := range append(items, networksPath+"/"+network) {
			for _, method := range []string{http.MethodGet, http.MethodDelete} {
				if method == http.MethodGet && path == networksPath+"/"+network {
					continue
				}
				status, data := f.send(t, method, path, "", token)
				require.Equal(t, http.StatusNotFound, status, "%s %s %s: %s", scope, method, path, data)
				assertPortNeutronError(t, []byte(data), "HTTPNotFound")
			}
		}
		status, data := f.send(t, http.MethodGet, "/network/v2.0/quotas", "", token)
		assert.Equal(t, http.StatusForbidden, status, "%s: %s", scope, data)
	}

	status, data := f.send(t, http.MethodGet, routers, "", unscoped)
	assert.Equal(t, http.StatusOK, status, "%s", data)
	assert.JSONEq(t, `{"routers":[]}`, data)
	for _, path := range items {
		status, data = f.send(t, http.MethodGet, path, "", unscoped)
		assert.Equal(t, http.StatusNotFound, status, "%s: %s", path, data)
	}

	for _, path := range append(items, networksPath+"/"+network) {
		status, data := f.send(t, http.MethodGet, path, "", f.admin)
		assert.Equal(t, http.StatusOK, status, "%s: %s", path, data)
	}
}
