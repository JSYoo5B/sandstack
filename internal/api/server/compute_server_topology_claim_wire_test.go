package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L342-L401
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/numa.py#L151-L168
func TestComputeServerTopologyUnevenNodesWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	fixture.flavor(t, "uneven", map[string]string{
		"hw:numa_nodes": "2", "hw:mem_page_size": "any",
		"hw:numa_cpus.0": "0-3", "hw:numa_mem.0": "255",
		"hw:numa_cpus.1": "^0", "hw:numa_mem.1": "257",
	})
	status, _, body := computeVersionCall(t, fixture.instance, fixture.token, "2.78", http.MethodPost, "/servers",
		`{"server":{"name":"guest","flavorRef":"uneven","imageRef":"`+fixtureImageID+`","networks":"none"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	_, _, shown := computeVersionCall(t, fixture.instance, fixture.token, "2.78", http.MethodGet,
		"/servers/"+createdServerID(t, body)+"/topology", "")

	assert.JSONEq(t, `{"pagesize_kb":4,"nodes":[{"vcpu_set":[0,1,2,3],"siblings":[],"memory_mb":255},`+
		`{"vcpu_set":[],"siblings":[],"memory_mb":257}]}`, string(shown))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/resource_tracker.py#L631-L639
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/instance_numa.py#L134-L141
func TestComputeServerTopologyWithoutHostWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	fixture := flavorConstraintFixture{
		instance: instance, clients: clients, token: clients.compute.ProviderClient.Token(),
		admin: issueAdminToken(t, instance, "").ID,
	}
	fixture.flavor(t, "pinned", map[string]string{"hw:cpu_policy": "dedicated", "hw:mem_page_size": "large"})
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	owner, err := openstack.NewNetworkV2(authenticateSecond(t, instance),
		gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic})
	require.NoError(t, err)
	foreign, err := groups.Create(t.Context(), owner, groups.CreateOpts{Name: "foreign"}).Extract()
	require.NoError(t, err)
	topology := func(extra string) string {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, admin, "2.78", http.MethodPost, "/servers",
			`{"server":{"name":"guest","flavorRef":"pinned","imageRef":"`+fixtureImageID+`",`+extra+`}}`)
		require.Equal(t, http.StatusAccepted, status, "%s", body)
		path := "/servers/" + createdServerID(t, body)
		_, _, shown := computeVersionCall(t, instance, admin, "2.78", http.MethodGet, path, "")
		require.Equal(t, `"ERROR"`, string(decodeComputeObject(t, shown, "server")["status"]))
		_, _, shown = computeVersionCall(t, instance, admin, "2.78", http.MethodGet, path+"/topology", "")
		return string(shown)
	}

	unscheduled := topology(`"networks":"none","availability_zone":"nova:elsewhere"`)
	aborted := topology(`"networks":"auto","security_groups":[{"name":"` + foreign.ID + `"}]`)

	assert.JSONEq(t, `{"pagesize_kb":-2,"nodes":[{"vcpu_set":[0,1,2,3],"siblings":[],"memory_mb":512,`+
		`"host_node":0,"cpu_pinning":{}}]}`, unscheduled)
	assert.JSONEq(t, `{"pagesize_kb":2048,"nodes":[{"vcpu_set":[0,1,2,3],"siblings":[],"memory_mb":512,`+
		`"host_node":-1,"cpu_pinning":{}}]}`, aborted)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L7499-L7531
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/resource_tracker.py#L631-L639
func TestComputeServerTopologyAfterFailedUnshelveWire(t *testing.T) {
	f := newPortBindingsFixture(t)
	flavorConstraintFixture{instance: f.instance, admin: f.admin}.flavor(t, "pinned",
		map[string]string{"hw:cpu_policy": "dedicated"})
	resources := createFloatingIPResources(t, authenticate(t, f.instance))
	compute := newBootClients(t, f.instance).compute
	created, err := servers.Create(t.Context(), compute, servers.CreateOpts{
		Name: "web", ImageRef: fixtureImageID, FlavorRef: "pinned",
		Networks: []servers.Network{{Port: resources.portID}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, compute, created.ID, "ACTIVE")
	topology := func() string {
		t.Helper()
		status, _, body := computeVersionCall(t, f.instance, f.admin, "2.78", http.MethodGet,
			"/servers/"+created.ID+"/topology", "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		return string(body)
	}
	placed := topology()
	status, data := f.send(t, http.MethodDelete, portsPath+"/"+resources.portID+"/bindings/sandstack", "", f.service)
	require.Equal(t, http.StatusNoContent, status, data)
	require.NoError(t, servers.Shelve(t.Context(), compute, created.ID).ExtractErr())
	shelved := topology()

	require.NoError(t, servers.Unshelve(t.Context(), compute, created.ID, servers.UnshelveOpts{}).ExtractErr())

	assert.JSONEq(t, `{"pagesize_kb":null,"nodes":[{"vcpu_set":[0,1,2,3],"siblings":[],"memory_mb":512,`+
		`"host_node":0,"cpu_pinning":{"0":0,"1":1,"2":2,"3":3}}]}`, placed)
	assert.JSONEq(t, placed, shelved)
	assert.JSONEq(t, `{"pagesize_kb":null,"nodes":[{"vcpu_set":[0,1,2,3],"siblings":[],"memory_mb":512,`+
		`"host_node":-1,"cpu_pinning":{}}]}`, topology())
}
