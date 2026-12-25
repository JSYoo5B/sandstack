package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/baremetal/v1/nodes"
	"github.com/gophercloud/gophercloud/v2/openstack/baremetal/v1/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (w bareMetalWire) create(path, body string) map[string]any {
	w.t.Helper()
	view, _ := w.send(http.MethodPost, path, body, http.StatusCreated)
	return view
}

func (w bareMetalWire) list(path, member string) []map[string]any {
	w.t.Helper()
	view, _ := w.send(http.MethodGet, path, "", http.StatusOK)
	items, ok := view[member].([]any)
	require.True(w.t, ok, "%v", view)
	listed := make([]map[string]any, len(items))
	for i, item := range items {
		listed[i] = item.(map[string]any)
	}
	return listed
}

func TestBareMetalPortgroupLifecycle(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	body := `{"node_uuid":"` + node + `","name":"bond","address":"0A:00:00:00:00:01","properties":{"miimon":100}}`

	group, headers := wire.send(http.MethodPost, "/portgroups", body, http.StatusCreated)
	duplicate := wire.refused(http.MethodPost, "/portgroups", body, http.StatusConflict)
	unknown := wire.refused(http.MethodPost, "/portgroups",
		`{"node_uuid":"6d9f2f0e-0000-4000-8000-000000000001"}`, http.StatusBadRequest)
	renamed, _ := wire.send(http.MethodPatch, "/portgroups/bond",
		`[{"op":"replace","path":"/name","value":"lag"},{"op":"replace","path":"/mode","value":"802.3ad"}]`,
		http.StatusOK)
	mode := wire.refused(http.MethodPatch, "/portgroups/lag", `[{"op":"remove","path":"/mode"}]`,
		http.StatusBadRequest)
	ofNode := wire.list("/nodes/"+node+"/portgroups", "portgroups")
	byAddress := wire.list("/portgroups?address=0a:00:00:00:00:01&detail=true", "portgroups")
	wire.send(http.MethodDelete, "/portgroups/lag", "", http.StatusNoContent)
	gone := wire.refused(http.MethodGet, "/portgroups/lag", "", http.StatusNotFound)

	uuid := group["uuid"].(string)
	assert.Equal(t, wire.instance.URL+bareMetalPath+"/portgroups/"+uuid, headers.Get("Location"))
	assert.Equal(t, "0a:00:00:00:00:01", group["address"])
	assert.Equal(t, "active-backup", group["mode"])
	assert.Equal(t, true, group["standalone_ports_supported"])
	assert.Equal(t, false, group["dynamic_portgroup"])
	assert.Equal(t, "A portgroup with name bond already exists.", duplicate)
	assert.Equal(t, "Node 6d9f2f0e-0000-4000-8000-000000000001 could not be found.", unknown)
	assert.Equal(t, "802.3ad", renamed["mode"])
	assert.Equal(t, "'mode' is a mandatory attribute and can not be removed", mode)
	require.Len(t, ofNode, 1)
	assert.Len(t, ofNode[0], 4)
	require.Len(t, byAddress, 1)
	assert.Equal(t, node, byAddress[0]["node_uuid"])
	assert.Equal(t, "Portgroup lag could not be found.", gone)
}

func TestBareMetalPortgroupsFollowTheMicroversion(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	group := wire.create("/portgroups", `{"node_uuid":"`+node+`"}`)["uuid"].(string)

	absent := wire.at("1.22").refused(http.MethodGet, "/portgroups", "", http.StatusNotFound)
	first, _ := wire.at("1.23").send(http.MethodGet, "/portgroups/"+group, "", http.StatusOK)
	wire.at("1.23").send(http.MethodGet, "/portgroups/"+group+"/ports", "", http.StatusNotFound)
	wire.at("1.23").send(http.MethodGet, "/nodes/"+node+"/portgroups", "", http.StatusNotFound)
	mode := wire.at("1.25").refused(http.MethodPost, "/portgroups",
		`{"node_uuid":"`+node+`","mode":"802.3ad"}`, http.StatusNotAcceptable)
	shard := wire.at("1.105").refused(http.MethodGet, "/portgroups?shard=a", "", http.StatusNotAcceptable)
	mixed := wire.refused(http.MethodGet, "/portgroups?shard=a&node="+node, "", http.StatusBadRequest)
	nested := wire.refused(http.MethodGet, "/nodes/"+node+"/portgroups/"+group, "", http.StatusBadRequest)

	assert.Equal(t, "The API is not supported for this version", absent)
	assert.NotContains(t, first, "mode")
	assert.NotContains(t, first, "dynamic_portgroup")
	assert.Equal(t, "Request not acceptable.", mode)
	assert.Equal(t, "Request not acceptable. The minimal required API version should be 1.106", shard)
	assert.Equal(t, "Filtering by node, address, or shard simultaneously is not supported.", mixed)
	assert.Equal(t, "Malformed request URI.", nested)
}

func TestBareMetalPagesPortgroupsFromAnyMarker(t *testing.T) {
	wire := newBareMetalWire(t)
	first := wire.createNode(`{"driver":"fake-hardware"}`)
	second := wire.createNode(`{"driver":"fake-hardware"}`)
	marker := wire.create("/portgroups", `{"node_uuid":"`+first+`"}`)["uuid"].(string)
	after := wire.create("/portgroups",
		`{"node_uuid":"`+second+`","address":"0a:00:00:00:00:01"}`)["uuid"].(string)
	wire.create("/ports", `{"node_uuid":"`+first+`","address":"0a:00:00:00:00:02"}`)
	outside := wire.list("/ports", "ports")[0]["uuid"].(string)
	wire.create("/ports", `{"node_uuid":"`+second+`","address":"0a:00:00:00:00:03","portgroup_uuid":"`+after+`"}`)

	ofNode := wire.list("/portgroups?node="+second+"&marker="+marker, "portgroups")
	byAddress := wire.list("/portgroups?address=0a:00:00:00:00:01&marker="+after, "portgroups")
	members := wire.list("/portgroups/"+after+"/ports?marker="+outside, "ports")
	limit := wire.refused(http.MethodGet, "/portgroups?limit="+strings.Repeat("1", 4301), "", http.StatusBadRequest)

	require.Len(t, ofNode, 1)
	assert.Equal(t, after, ofNode[0]["uuid"])
	assert.Len(t, byAddress, 1)
	require.Len(t, members, 1)
	assert.Equal(t, "0a:00:00:00:00:03", members[0]["address"])
	assert.Contains(t, limit, "Expected an integer for limit: ")
}

func TestBareMetalPortgroupNamesMayLookLikeUUIDs(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	name := "6d9f2f0e-0000-4000-8000-000000000001"

	group := wire.create("/portgroups", `{"node_uuid":"`+node+`","name":"`+name+`"}`)
	byName := wire.refused(http.MethodGet, "/portgroups/"+name, "", http.StatusNotFound)

	assert.Equal(t, name, group["name"])
	assert.Equal(t, "Portgroup "+name+" could not be found.", byName)
}

func TestBareMetalVirtualMediaKeepsTheLock(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	path := "/nodes/" + node + "/vmedia"
	body := `{"device_type":"cdrom","image_url":"http://192.0.2.1/boot.iso"}`
	wire.provision(node, "manage")
	wire.control(http.MethodPut, "/hold-operations")
	wire.provision(node, "provide")

	locked := wire.refused(http.MethodPost, path, body, http.StatusConflict)
	wire.control(http.MethodPut, "/nodes/"+node+"/await-callback")
	wire.send(http.MethodPost, path, body, http.StatusNoContent)
	waiting := wire.states(node)["provision_state"]
	completed := wire.control(http.MethodPut, "/nodes/"+node+"/complete-operation")

	assert.Contains(t, locked, "is locked by host sandstack")
	assert.Equal(t, "clean wait", waiting)
	assert.Equal(t, http.StatusNoContent, completed)
	assert.Equal(t, "available", wire.states(node)["provision_state"])
}

func TestBareMetalPortsJoinPortgroups(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	other := wire.createNode(`{"driver":"fake-hardware"}`)
	group := wire.create("/portgroups",
		`{"node_uuid":"`+node+`","name":"bond","standalone_ports_supported":false}`)["uuid"].(string)
	port := func(address, node, rest string) string {
		return `{"address":"` + address + `","node_uuid":"` + node + `","portgroup_uuid":"` + group + `"` + rest + `}`
	}

	standalone := wire.refused(http.MethodPost, "/ports", port("0a:00:00:00:00:01", node, `,"pxe_enabled":true`),
		http.StatusConflict)
	member := wire.create("/ports",
		port("0a:00:00:00:00:01", node, `,"pxe_enabled":false,"physical_network":"physnet1"`))
	adopted, _ := wire.send(http.MethodGet, "/portgroups/bond", "", http.StatusOK)
	foreign := wire.refused(http.MethodPost, "/ports", port("0a:00:00:00:00:02", other, ""), http.StatusBadRequest)
	apart := wire.refused(http.MethodPost, "/ports",
		port("0a:00:00:00:00:02", node, `,"physical_network":"physnet2"`), http.StatusConflict)
	members := wire.list("/portgroups/"+group+"/ports", "ports")
	filtered := wire.list("/ports?portgroup=bond", "ports")
	byName := wire.refused(http.MethodGet, "/portgroups/bond/ports", "", http.StatusNotFound)
	occupied := wire.refused(http.MethodDelete, "/portgroups/bond", "", http.StatusBadRequest)
	moved := wire.refused(http.MethodPatch, "/portgroups/bond",
		`[{"op":"replace","path":"/node_uuid","value":"`+other+`"}]`, http.StatusBadRequest)
	path := "/ports/" + member["uuid"].(string)
	own := wire.refused(http.MethodPatch, path,
		`[{"op":"replace","path":"/physical_network","value":"physnet2"}]`, http.StatusBadRequest)
	wire.send(http.MethodPatch, "/portgroups/bond",
		`[{"op":"replace","path":"/physical_network","value":"physnet3"}]`, http.StatusOK)
	rewired, _ := wire.send(http.MethodGet, path, "", http.StatusOK)
	left, _ := wire.send(http.MethodPatch, path, `[{"op":"remove","path":"/portgroup_uuid"}]`, http.StatusOK)
	wire.send(http.MethodDelete, "/portgroups/bond", "", http.StatusNoContent)

	assert.Contains(t, standalone, "Port group "+group+" doesn't support standalone ports.")
	assert.Equal(t, group, member["portgroup_uuid"])
	assert.Equal(t, "physnet1", adopted["physical_network"])
	assert.Equal(t, "Invalid portgroup "+group+".", foreign)
	assert.Equal(t, "Port with physical network physnet2 cannot become a member of port group "+group+
		" which has ports in physical network physnet1.", apart)
	assert.Len(t, members, 1)
	assert.Len(t, filtered, 1)
	assert.Equal(t, "Portgroup bond could not be found.", byName)
	assert.Contains(t, occupied, "contains ports.")
	assert.Contains(t, moved, "because there are ports associated with this portgroup.")
	assert.Equal(t, "physical_network cannot be changed while the port belongs to a portgroup.", own)
	assert.Equal(t, "physnet3", rewired["physical_network"])
	assert.Nil(t, left["portgroup_uuid"])
}

func TestBareMetalPortgroupsFollowTheNode(t *testing.T) {
	system := newBareMetalWire(t)
	project := system.as(issueAdminToken(t, system.instance, "").ID)
	hidden := system.createNode(`{"driver":"fake-hardware"}`)
	own := project.createNode(`{"driver":"fake-hardware"}`)
	system.create("/portgroups", `{"node_uuid":"`+hidden+`","name":"hidden"}`)
	system.create("/portgroups", `{"node_uuid":"`+own+`","name":"own"}`)

	listed := project.list("/portgroups", "portgroups")
	concealed := project.refused(http.MethodGet, "/portgroups/hidden", "", http.StatusNotFound)
	project.refused(http.MethodPost, "/portgroups", `{"node_uuid":"`+hidden+`"}`, http.StatusForbidden)
	system.send(http.MethodDelete, "/nodes/"+own, "", http.StatusNoContent)
	left := system.list("/portgroups", "portgroups")

	require.Len(t, listed, 1)
	assert.Equal(t, "own", listed[0]["name"])
	assert.Equal(t, "Portgroup hidden could not be found.", concealed)
	assert.Len(t, left, 1)
}

func TestBareMetalChassisHoldNodes(t *testing.T) {
	wire := newBareMetalWire(t)
	chassis := wire.create("/chassis", `{"description":"rack 1"}`)["uuid"].(string)
	node := wire.createNode(`{"driver":"fake-hardware","chassis_uuid":"` + chassis + `"}`)
	wire.createNode(`{"driver":"fake-hardware"}`)
	path := "/chassis/" + chassis

	unknown := wire.refused(http.MethodPost, "/nodes",
		`{"driver":"fake-hardware","chassis_uuid":"6d9f2f0e-0000-4000-8000-000000000001"}`, http.StatusBadRequest)
	updated, _ := wire.send(http.MethodPatch, path,
		`[{"op":"replace","path":"/description","value":"rack 2"}]`, http.StatusOK)
	identity := wire.refused(http.MethodPatch, path,
		`[{"op":"replace","path":"/uuid","value":"6d9f2f0e-0000-4000-8000-000000000001"}]`, http.StatusBadRequest)
	listed := wire.list("/chassis", "chassis")
	below := wire.list(path+"/nodes", "nodes")
	filtered := wire.list("/nodes/detail?chassis_uuid="+chassis, "nodes")
	occupied := wire.refused(http.MethodDelete, path, "", http.StatusBadRequest)
	removal := `[{"op":"remove","path":"/chassis_uuid"}]`
	wire.at("1.24").refused(http.MethodPatch, "/nodes/"+node, removal, http.StatusNotAcceptable)
	wire.send(http.MethodPatch, "/nodes/"+node, removal, http.StatusOK)
	wire.send(http.MethodDelete, path, "", http.StatusNoContent)
	gone := wire.refused(http.MethodGet, path, "", http.StatusNotFound)
	project := wire.as(issueAdminToken(t, wire.instance, "").ID)
	scope := project.refused(http.MethodGet, "/chassis", "", http.StatusInternalServerError)

	assert.Equal(t, "Chassis 6d9f2f0e-0000-4000-8000-000000000001 could not be found.", unknown)
	assert.Equal(t, "rack 2", updated["description"])
	assert.Equal(t, "Cannot overwrite UUID for an existing Chassis.", identity)
	require.Len(t, listed, 1)
	assert.Len(t, listed[0], 3)
	require.Len(t, below, 1)
	assert.Equal(t, node, below[0]["uuid"])
	require.Len(t, filtered, 1)
	assert.Equal(t, chassis, filtered[0]["chassis_uuid"])
	assert.Contains(t, occupied, "contains nodes.")
	assert.Equal(t, "Chassis "+chassis+" could not be found.", gone)
	assert.Contains(t, scope, "requires a scope of ['system']")
}

func TestBareMetalShardsAndChildren(t *testing.T) {
	wire := newBareMetalWire(t)
	parent := wire.createNode(`{"driver":"fake-hardware","name":"parent"}`)
	child := wire.createNode(`{"driver":"fake-hardware","shard":"east","parent_node":"` + parent + `"}`)
	wire.createNode(`{"driver":"fake-hardware","shard":"east"}`)

	shards, _ := wire.send(http.MethodGet, "/shards", "", http.StatusOK)
	children, _ := wire.send(http.MethodGet, "/nodes/parent/children", "", http.StatusOK)
	old := wire.at("1.81").refused(http.MethodGet, "/shards", "", http.StatusNotFound)

	assert.Equal(t, map[string]any{"shards": []any{
		map[string]any{"name": "east", "count": 2.0}, map[string]any{"name": "None", "count": 1.0},
	}}, shards)
	assert.Equal(t, map[string]any{
		"children": []any{child},
		"links": map[string]any{
			"href": wire.instance.URL + bareMetalPath + "/nodes?parent_node=" + parent, "rel": "children",
		},
	}, children)
	assert.Equal(t, "The API version does not allow shards", old)
}

func TestGophercloudUsesBareMetalPortgroupsAndVirtualMedia(t *testing.T) {
	client, wire := bareMetalClient(t)
	client.Microversion = "1.93"
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	group := wire.create("/portgroups", `{"node_uuid":"`+node+`"}`)["uuid"].(string)

	port, err := ports.Create(t.Context(), client, ports.CreateOpts{
		NodeUUID: node, Address: "0a:00:00:00:00:01", PortGroupUUID: group,
	}).Extract()
	require.NoError(t, err)
	// An address that must never be contacted.
	attached := nodes.AttachVirtualMedia(t.Context(), client, node, nodes.AttachVirtualMediaOpts{
		DeviceType: nodes.VirtualMediaCD, ImageURL: "http://192.0.2.1/boot.iso",
	}).ExtractErr()
	attachment := wire.states(node)["last_error"]
	detached := nodes.DetachVirtualMedia(t.Context(), client, node, nodes.DetachVirtualMediaOpts{
		DeviceTypes: []nodes.VirtualMediaDeviceType{nodes.VirtualMediaCD},
	}).ExtractErr()
	detachment := wire.states(node)["last_error"]
	media := nodes.GetVirtualMedia(t.Context(), client, node).Err

	assert.Equal(t, group, port.PortGroupUUID)
	require.NoError(t, attached)
	assert.Equal(t, "Could not attach device cdrom to node "+node+": Driver fake-hardware does not support "+
		"attach_virtual_media (disabled or not implemented).", attachment)
	require.NoError(t, detached)
	assert.Equal(t, "Could not detach device(s) ['cdrom'] from node "+node+": Driver fake-hardware does not support "+
		"detach_virtual_media (disabled or not implemented).", detachment)
	assert.ErrorContains(t, media, "does not support get_virtual_media")
}

func TestBareMetalChecksVirtualMediaRequests(t *testing.T) {
	wire := newBareMetalWire(t)
	path := "/nodes/" + wire.createNode(`{"driver":"fake-hardware"}`) + "/vmedia"

	scheme := wire.refused(http.MethodPost, path, `{"device_type":"cdrom","image_url":"file:///etc/hosts"}`,
		http.StatusBadRequest)
	device := wire.refused(http.MethodDelete, path+"?device_types=cdrom,tape", "", http.StatusBadRequest)
	wire.at("1.88").send(http.MethodPost, path, `{}`, http.StatusNotFound)
	wire.at("1.92").send(http.MethodGet, path, "", http.StatusNotFound)

	assert.Equal(t, "Unsupported or missing URL scheme: file", scheme)
	assert.Equal(t, "Invalid device type(s) tape (valid are disk, cdrom, floppy)", device)
}

func TestBareMetalBackfillOfALockedNodeEndsInError(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	wire.control(http.MethodPut, "/hold-operations")
	wire.provision(node, "manage")

	wire.refused(http.MethodPost, "/allocations", `{"node":"`+node+`","name":"job","resource_class":"gold"}`,
		http.StatusConflict)
	allocation, _ := wire.send(http.MethodGet, "/allocations/job", "", http.StatusOK)

	assert.Equal(t, "error", allocation["state"])
	assert.Contains(t, allocation["last_error"], "Unexpected exception during allocation: Node "+node+" is locked")
}
