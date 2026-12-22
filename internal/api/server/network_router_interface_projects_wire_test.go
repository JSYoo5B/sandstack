package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L814-L980
func TestNeutronRouterInterfacesAcrossProjectsWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance)
	member := authenticateSecond(t, instance)
	adminToken := issueAdminToken(t, instance, "")
	ownerAuth := map[string]string{"X-Auth-Token": owner.Token()}
	adminAuth := map[string]string{"X-Auth-Token": adminToken.ID}
	memberAuth := map[string]string{"X-Auth-Token": member.Token()}
	memberProject := tokenProjectID(t, member)
	endpoint := gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic}
	memberClient, err := openstack.NewNetworkV2(member, endpoint)
	require.NoError(t, err)
	create := func(auth map[string]string, path, resource, fields string) string {
		status, _, body := request(t, instance, http.MethodPost, networkPath+"/v2.0/"+path,
			fmt.Sprintf(`{%q:{%s}}`, resource, fields), auth)
		require.Equal(t, http.StatusCreated, status, "%s", body)
		var response map[string]struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		return response[resource].ID
	}
	network := func(auth map[string]string, shared bool, cidr string) (string, string) {
		id := create(auth, "networks", "network", fmt.Sprintf(`"shared":%t`, shared))
		subnet := create(auth, "subnets", "subnet", fmt.Sprintf(
			`"network_id":%q,"ip_version":4,"cidr":"%s.0/24",`+
				`"allocation_pools":[{"start":"%s.10","end":"%s.20"}]`, id, cidr, cidr, cidr))
		return id, subnet
	}
	rbacNetwork, rbacSubnet := network(ownerAuth, false, "192.0.2")
	create(ownerAuth, "rbac-policies", "rbac_policy", fmt.Sprintf(
		`"object_type":"network","object_id":%q,"action":"access_as_shared","target_tenant":%q`,
		rbacNetwork, memberProject))
	sharedNetwork, sharedSubnet := network(adminAuth, true, "198.51.100")
	_, memberSubnet := network(memberAuth, false, "203.0.113")
	_, adminSubnet := network(adminAuth, false, "10.9.0")
	memberRouter := create(memberAuth, "routers", "router", `"name":"member"`)
	adminRouter := create(adminAuth, "routers", "router", `"name":"admin"`)

	for _, networkID := range []string{rbacNetwork, sharedNetwork} {
		port := create(memberAuth, "ports", "port", fmt.Sprintf(`"network_id":%q`, networkID))

		added, err := routers.AddInterface(t.Context(), memberClient, memberRouter,
			routers.AddInterfaceOpts{PortID: port}).Extract()
		require.NoError(t, err)
		attached, err := ports.Get(t.Context(), memberClient, added.PortID).Extract()
		require.NoError(t, err)
		_, err = routers.RemoveInterface(t.Context(), memberClient, memberRouter,
			routers.RemoveInterfaceOpts{PortID: port}).Extract()
		require.NoError(t, err)

		assert.Equal(t, "network:router_interface", attached.DeviceOwner)
		assert.Equal(t, memberRouter, attached.DeviceID)
	}

	added, err := routers.AddInterface(t.Context(), memberClient, memberRouter,
		routers.AddInterfaceOpts{SubnetID: rbacSubnet}).Extract()
	require.NoError(t, err)
	interfacePort, err := ports.Get(t.Context(), memberClient, added.PortID).Extract()
	require.NoError(t, err)
	_, err = routers.RemoveInterface(t.Context(), memberClient, memberRouter,
		routers.RemoveInterfaceOpts{SubnetID: rbacSubnet}).Extract()
	require.NoError(t, err)
	assert.Equal(t, memberProject, interfacePort.ProjectID)
	assert.Equal(t, "192.0.2.1", interfacePort.FixedIPs[0].IPAddress)

	outside := create(adminAuth, "ports", "port", fmt.Sprintf(
		`"network_id":%q,"project_id":%q,"fixed_ips":[{"subnet_id":%q,"ip_address":"198.51.100.30"}]`,
		sharedNetwork, memberProject, sharedSubnet))
	foreign := create(adminAuth, "ports", "port", fmt.Sprintf(`"network_id":%q`, sharedNetwork))
	routerPath := routersPath + "/" + memberRouter + "/add_router_interface"
	for _, test := range []struct {
		body, kind, message string
		status              int
	}{
		{
			fmt.Sprintf(`{"subnet_id":%q}`, sharedSubnet), "BadRequest",
			"Bad router request: Cannot add interface to router because subnet " + sharedSubnet +
				" is not owned by project making the request.", http.StatusBadRequest,
		},
		{
			fmt.Sprintf(`{"port_id":%q}`, outside), "BadRequest",
			"Bad router request: Cannot add interface to router because specified port " + outside +
				" has an IP address out of the allocation pool of subnet " + sharedSubnet +
				", which is not owned by the project making the request.", http.StatusBadRequest,
		},
		{fmt.Sprintf(`{"subnet_id":%q}`, adminSubnet), "SubnetNotFound", "", http.StatusNotFound},
		{fmt.Sprintf(`{"port_id":%q}`, foreign), "PortNotFound", "", http.StatusNotFound},
	} {
		status, _, body := request(t, instance, http.MethodPut, routerPath, test.body, memberAuth)

		require.Equal(t, test.status, status, "%s", body)
		assertPortNeutronError(t, body, test.kind)
		if test.message != "" {
			assert.JSONEq(t, neutronError(test.kind, test.message), string(body))
		}
	}

	change := func(action, fields string) string {
		status, _, body := request(t, instance, http.MethodPut,
			routersPath+"/"+adminRouter+"/"+action+"_router_interface", "{"+fields+"}", adminAuth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var response struct {
			ProjectID string `json:"project_id"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		return response.ProjectID
	}

	bySubnet := change("add", fmt.Sprintf(`"subnet_id":%q`, memberSubnet))
	byPort := change("add", fmt.Sprintf(`"port_id":%q`, outside))
	change("remove", fmt.Sprintf(`"subnet_id":%q`, memberSubnet))
	change("remove", fmt.Sprintf(`"port_id":%q`, outside))

	assert.Equal(t, adminToken.Project.ID, bySubnet)
	assert.Equal(t, memberProject, byPort)
}
