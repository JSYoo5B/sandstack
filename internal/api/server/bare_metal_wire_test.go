package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/api/server"
)

const bareMetalPath = "/baremetal/v1"

func startBareMetalServer(t *testing.T) *httptest.Server {
	t.Helper()
	config := testConfig("")
	config.BareMetal = true
	handler, err := server.New(config)
	require.NoError(t, err)
	instance := httptest.NewServer(handler)
	t.Cleanup(instance.Close)
	return instance
}

type bareMetalWire struct {
	t        *testing.T
	instance *httptest.Server
	token    string
	version  string
}

// newBareMetalWire signs in with the admin role on the whole system.
func newBareMetalWire(t *testing.T) bareMetalWire {
	t.Helper()
	instance := startBareMetalServer(t)
	return bareMetalWire{
		t: t, instance: instance, token: issueAdminToken(t, instance, `{"scope":"system"}`).ID, version: "latest",
	}
}

func (w bareMetalWire) as(token string) bareMetalWire { w.token = token; return w }

func (w bareMetalWire) at(version string) bareMetalWire { w.version = version; return w }

func (w bareMetalWire) send(method, path, body string, want int) (map[string]any, http.Header) {
	w.t.Helper()
	status, received, data := request(w.t, w.instance, method, bareMetalPath+path, body, map[string]string{
		"X-Auth-Token": w.token, "X-OpenStack-Ironic-API-Version": w.version, "Content-Type": "application/json",
	})
	require.Equal(w.t, want, status, "%s %s: %s", method, path, data)
	if len(data) == 0 {
		return nil, received
	}
	var decoded map[string]any
	require.NoError(w.t, json.Unmarshal(data, &decoded), "%s", data)
	return decoded, received
}

// refused returns the text that Ironic nests in its error member.
func (w bareMetalWire) refused(method, path, body string, want int) string {
	w.t.Helper()
	view, _ := w.send(method, path, body, want)
	nested, ok := view["error_message"].(string)
	require.True(w.t, ok, "%v", view)
	var fault struct {
		Code    string `json:"faultcode"`
		Message string `json:"faultstring"`
	}
	require.NoError(w.t, json.Unmarshal([]byte(nested), &fault), nested)
	return fault.Message
}

func (w bareMetalWire) control(method, path string) int {
	w.t.Helper()
	status, _, _ := request(w.t, w.instance, method, "/_sandstack/bare-metal"+path, "", adminHeaders)
	return status
}

func (w bareMetalWire) createNode(body string) string {
	w.t.Helper()
	node, _ := w.send(http.MethodPost, "/nodes", body, http.StatusCreated)
	return node["uuid"].(string)
}

func (w bareMetalWire) provision(node, target string) {
	w.t.Helper()
	w.send(http.MethodPut, "/nodes/"+node+"/states/provision", `{"target":"`+target+`"}`, http.StatusAccepted)
}

func (w bareMetalWire) states(node string) map[string]any {
	w.t.Helper()
	states, _ := w.send(http.MethodGet, "/nodes/"+node+"/states", "", http.StatusOK)
	return states
}

func (w bareMetalWire) availableNode(fields string) string {
	w.t.Helper()
	node := w.createNode(`{"driver":"fake-hardware"` + fields + `}`)
	w.provision(node, "manage")
	w.provision(node, "provide")
	return node
}

func TestBareMetalDiscoveryNeedsNoToken(t *testing.T) {
	instance := startBareMetalServer(t)

	rootStatus, _, root := request(t, instance, http.MethodGet, "/baremetal", "", nil)
	versionStatus, headers, version := request(t, instance, http.MethodGet, bareMetalPath, "", nil)
	nodeStatus, refusal, body := request(t, instance, http.MethodGet, bareMetalPath+"/nodes", "", nil)

	require.Equal(t, http.StatusOK, rootStatus)
	require.Equal(t, http.StatusOK, versionStatus)
	assert.JSONEq(t, `{
		"name": "OpenStack Ironic API",
		"description": "Ironic is an OpenStack project which enables the provision and management of baremetal machines.",
		"default_version": {
			"id": "v1", "status": "CURRENT", "min_version": "1.1", "version": "1.115",
			"links": [{"href": "`+instance.URL+`/baremetal/v1/", "rel": "self"}]
		},
		"versions": [{
			"id": "v1", "status": "CURRENT", "min_version": "1.1", "version": "1.115",
			"links": [{"href": "`+instance.URL+`/baremetal/v1/", "rel": "self"}]
		}]
	}`, string(root))
	assert.Equal(t, "1.1", headers.Get("X-OpenStack-Ironic-API-Version"))
	assert.Equal(t, "1.115", headers.Get("X-OpenStack-Ironic-API-Maximum-Version"))
	assert.NotContains(t, string(version), "allocations")
	assert.Equal(t, http.StatusUnauthorized, nodeStatus)
	assert.NotEmpty(t, refusal.Get("Openstack-Request-Id"))
	assert.Contains(t, refusal.Get("WWW-Authenticate"), "Keystone uri=")
	assert.JSONEq(t, `{"error":{"code":401,"title":"Unauthorized",
		"message":"The request you have made requires authentication."}}`, string(body))
}

func TestBareMetalRefusesUnknownMicroversions(t *testing.T) {
	wire := newBareMetalWire(t)
	for version, want := range map[string]string{
		"1.116": "Version 1.116 was requested but the minor version is not supported by this service. " +
			"The supported version range is: [1.1, 1.115].",
		"2.1": "Mutually exclusive versions requested. Version 2.1 requested but not supported by this service. " +
			"The supported version range is: [1.1, 1.115].",
		"one": "Invalid value for X-OpenStack-Ironic-API-Version header",
	} {
		t.Run(version, func(t *testing.T) {
			view, _ := wire.at(version).send(http.MethodGet, "/nodes", "", http.StatusNotAcceptable)

			assert.JSONEq(t, `{"code":406,"title":"Not Acceptable","description":"`+want+`"}`,
				view["error_message"].(string))
		})
	}
}

func TestBareMetalNodeFieldsFollowTheMicroversion(t *testing.T) {
	wire := newBareMetalWire(t)
	created, headers := wire.send(http.MethodPost, "/nodes",
		`{"driver":"fake-hardware","name":"node-1","resource_class":"gold"}`, http.StatusCreated)
	uuid := created["uuid"].(string)

	old, _ := wire.at("1.1").send(http.MethodGet, "/nodes/"+uuid, "", http.StatusOK)
	chosen, _ := wire.send(http.MethodGet, "/nodes/node-1?fields=name,resource_class", "", http.StatusOK)
	tooNew := wire.at("1.20").refused(http.MethodGet, "/nodes/"+uuid+"?fields=resource_class", "", http.StatusNotAcceptable)
	unknown := wire.refused(http.MethodGet, "/nodes/"+uuid+"?fields=color", "", http.StatusBadRequest)

	assert.Equal(t, wire.instance.URL+bareMetalPath+"/nodes/"+uuid, headers.Get("Location"))
	assert.Equal(t, "enroll", created["provision_state"])
	assert.Equal(t, "noop", created["network_interface"])
	assert.Equal(t, "sandstack", created["conductor"])
	assert.Nil(t, created["power_state"])
	assert.NotContains(t, old, "name")
	assert.NotContains(t, old, "resource_class")
	assert.NotContains(t, old, "states")
	assert.Len(t, chosen, 3)
	assert.Equal(t, "gold", chosen["resource_class"])
	assert.Equal(t, "Request not acceptable.", tooNew)
	assert.Equal(t, "Field color is not a valid field.", unknown)
}

func TestBareMetalMasksCredentialsAndKeepsThem(t *testing.T) {
	wire := newBareMetalWire(t)
	created, _ := wire.send(http.MethodPost, "/nodes", `{"driver":"fake-hardware","driver_info":{
		"ipmi_address":"192.0.2.10","ipmi_username":"root","ipmi_password":"hunter2","snmp_auth_key":"k"}}`,
		http.StatusCreated)

	patched, _ := wire.send(http.MethodPatch, "/nodes/"+created["uuid"].(string),
		`[{"op":"add","path":"/driver_info/ipmi_port","value":"623"},{"op":"add","path":"/extra/rack","value":"r1"}]`,
		http.StatusOK)

	info := patched["driver_info"].(map[string]any)
	assert.Equal(t, "******", created["driver_info"].(map[string]any)["ipmi_password"])
	assert.Equal(t, "******", info["ipmi_password"])
	assert.Equal(t, "******", info["snmp_auth_key"])
	assert.Equal(t, "root", info["ipmi_username"])
	assert.Equal(t, "623", info["ipmi_port"])
	assert.Equal(t, map[string]any{"rack": "r1"}, patched["extra"])
	assert.NotNil(t, patched["updated_at"])
}

func TestBareMetalNodePatchRefusals(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware","name":"taken"}`)
	other := wire.createNode(`{"driver":"fake-hardware"}`)
	path := "/nodes/" + other

	duplicate := wire.refused(http.MethodPatch, path,
		`[{"op":"add","path":"/name","value":"taken"}]`, http.StatusConflict)
	driver := wire.refused(http.MethodPatch, path,
		`[{"op":"replace","path":"/driver","value":"ipmi"}]`, http.StatusBadRequest)
	missing := wire.refused(http.MethodGet, "/nodes/absent", "", http.StatusNotFound)
	wire.refused(http.MethodPatch, path, `[{"op":"move","path":"/name"}]`, http.StatusBadRequest)
	wire.refused(http.MethodPatch, path,
		`[{"op":"replace","path":"/provision_state","value":"active"}]`, http.StatusBadRequest)

	assert.Contains(t, duplicate, "taken")
	assert.Contains(t, driver, "ipmi")
	assert.Equal(t, "Node absent could not be found.", missing)
	assert.Equal(t, "enroll", wire.states(node)["provision_state"])
}

func TestBareMetalProvisioningFinishesAtOnce(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	path := "/nodes/" + node + "/states/provision"

	tooEarly := wire.refused(http.MethodPut, path, `{"target":"active"}`, http.StatusBadRequest)
	_, headers := wire.send(http.MethodPut, path, `{"target":"manage"}`, http.StatusAccepted)
	for _, step := range [][2]string{
		{"inspect", "manageable"}, {"provide", "available"}, {"active", "active"}, {"rebuild", "active"},
		{"deleted", "available"},
	} {
		wire.provision(node, step[0])
		assert.Equal(t, step[1], wire.states(node)["provision_state"], step[0])
	}

	assert.Equal(t, `The requested action "active" can not be performed on node "`+node+
		`" while it is in state "enroll".`, tooEarly)
	assert.Equal(t, wire.instance.URL+bareMetalPath+"/nodes/"+node+"/states", headers.Get("Location"))
	assert.Nil(t, wire.states(node)["target_provision_state"])
}

func TestBareMetalMaintenanceRefusesDeployment(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.availableNode("")
	wire.send(http.MethodPut, "/nodes/"+node+"/maintenance", `{"reason":"broken fan"}`, http.StatusAccepted)

	refused := wire.refused(http.MethodPut, "/nodes/"+node+"/states/provision", `{"target":"active"}`,
		http.StatusBadRequest)
	kept, _ := wire.send(http.MethodGet, "/nodes/"+node, "", http.StatusOK)
	wire.send(http.MethodDelete, "/nodes/"+node+"/maintenance", "", http.StatusAccepted)
	wire.provision(node, "active")

	assert.Equal(t, "The provisioning operation can't be performed on node "+node+
		" because it's in maintenance mode.", refused)
	assert.Equal(t, "broken fan", kept["maintenance_reason"])
	assert.Equal(t, "active", wire.states(node)["provision_state"])
}

func TestBareMetalHeldOperationLocksTheNode(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.availableNode("")
	require.Equal(t, http.StatusNoContent, wire.control(http.MethodPut, "/hold-operations"))
	wire.provision(node, "active")

	held, _ := wire.send(http.MethodGet, "/nodes/"+node, "", http.StatusOK)
	locked := wire.refused(http.MethodPut, "/nodes/"+node+"/states/power", `{"target":"power on"}`, http.StatusConflict)
	failed := wire.control(http.MethodPut, "/nodes/"+node+"/fail-operation")
	after := wire.states(node)
	wire.provision(node, "active")
	completed := wire.control(http.MethodPut, "/nodes/"+node+"/complete-operation")
	nothing := wire.control(http.MethodPut, "/nodes/"+node+"/complete-operation")
	absent := wire.control(http.MethodPut, "/nodes/absent/complete-operation")

	assert.Equal(t, "deploying", held["provision_state"])
	assert.Equal(t, "active", held["target_provision_state"])
	assert.Equal(t, "sandstack", held["reservation"])
	assert.Equal(t, "Node "+node+" is locked by host sandstack, please retry after the current operation is completed.",
		locked)
	assert.Equal(t, http.StatusNoContent, failed)
	assert.Equal(t, "deploy failed", after["provision_state"])
	assert.NotEmpty(t, after["last_error"])
	assert.Equal(t, http.StatusNoContent, completed)
	assert.Equal(t, "active", wire.states(node)["provision_state"])
	assert.Equal(t, http.StatusConflict, nothing)
	assert.Equal(t, http.StatusNotFound, absent)
}

func TestBareMetalCannotAbortAnInspectionThatWaits(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	wire.provision(node, "manage")
	wire.control(http.MethodPut, "/hold-operations")
	wire.provision(node, "inspect")

	early := wire.refused(http.MethodPut, "/nodes/"+node+"/states/provision", `{"target":"abort"}`, http.StatusConflict)
	waited := wire.control(http.MethodPut, "/nodes/"+node+"/await-callback")
	waiting := wire.states(node)["provision_state"]
	legacy := wire.at("1.38").states(node)["provision_state"]
	unsupported := wire.refused(http.MethodPut, "/nodes/"+node+"/states/provision", `{"target":"abort"}`,
		http.StatusBadRequest)
	still := wire.states(node)["provision_state"]
	failed := wire.control(http.MethodPut, "/nodes/"+node+"/fail-operation")

	assert.Contains(t, early, "locked")
	assert.Equal(t, http.StatusNoContent, waited)
	assert.Equal(t, "inspect wait", waiting)
	assert.Equal(t, "inspecting", legacy)
	assert.Equal(t, "Driver fake-hardware does not support abort (disabled or not implemented).", unsupported)
	assert.Equal(t, "inspect wait", still)
	assert.Equal(t, http.StatusNoContent, failed)
	assert.Equal(t, "inspect failed", wire.states(node)["provision_state"])
}

func TestBareMetalUnholdsAHeldClean(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	wire.provision(node, "manage")
	wire.control(http.MethodPut, "/hold-operations")
	wire.provision(node, "provide")

	held := wire.control(http.MethodPut, "/nodes/"+node+"/enter-hold")
	state := wire.states(node)["provision_state"]
	stuck := wire.control(http.MethodPut, "/nodes/"+node+"/complete-operation")
	wire.provision(node, "unhold")
	waiting := wire.states(node)["provision_state"]
	completed := wire.control(http.MethodPut, "/nodes/"+node+"/complete-operation")

	assert.Equal(t, http.StatusNoContent, held)
	assert.Equal(t, "clean hold", state)
	assert.Equal(t, http.StatusConflict, stuck)
	assert.Equal(t, "clean wait", waiting)
	assert.Equal(t, http.StatusNoContent, completed)
	assert.Equal(t, "available", wire.states(node)["provision_state"])
}

func TestBareMetalPowerAndManagement(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	path := "/nodes/" + node

	wire.send(http.MethodPut, path+"/states/power", `{"target":"power on"}`, http.StatusAccepted)
	on := wire.states(node)
	wire.send(http.MethodPut, path+"/states/power", `{"target":"soft power off","timeout":5}`, http.StatusAccepted)
	off := wire.states(node)
	unknown := wire.refused(http.MethodPut, path+"/states/power", `{"target":"dim"}`, http.StatusBadRequest)
	timeout := wire.refused(http.MethodPut, path+"/states/power", `{"target":"power on","timeout":0}`, http.StatusBadRequest)
	missing := wire.refused(http.MethodPut, path+"/states/power", `{}`, http.StatusBadRequest)
	device, _ := wire.send(http.MethodGet, path+"/management/boot_device", "", http.StatusOK)
	refusedDevice := wire.refused(http.MethodPut, path+"/management/boot_device", `{"boot_device":"disk"}`,
		http.StatusBadRequest)
	nmi := wire.refused(http.MethodPut, path+"/management/inject_nmi", "", http.StatusBadRequest)
	vendor := wire.refused(http.MethodPost, path+"/vendor_passthru?method=blink", `{}`, http.StatusBadRequest)
	inventory := wire.refused(http.MethodGet, path+"/inventory", "", http.StatusNotFound)
	valid, _ := wire.send(http.MethodGet, "/nodes/validate?node="+node, "", http.StatusOK)

	assert.Equal(t, "power on", on["power_state"])
	assert.Nil(t, on["target_power_state"])
	assert.Equal(t, "power off", off["power_state"])
	assert.Contains(t, unknown, `The requested action "dim" can not be performed on node "`+node+`"`)
	assert.Equal(t, "timeout has to be positive integer", timeout)
	assert.Equal(t, "Missing mandatory parameter: target", missing)
	assert.Equal(t, map[string]any{"boot_device": "pxe", "persistent": false}, device)
	assert.Equal(t, "Invalid boot device disk specified.", refusedDevice)
	assert.Equal(t, "Driver fake-hardware does not support inject_nmi (disabled or not implemented).", nmi)
	assert.Equal(t, "No handler for method blink", vendor)
	assert.Equal(t, "Node inventory record for node "+node+" could not be found.", inventory)
	assert.Len(t, valid, 12)
	assert.Equal(t, map[string]any{"result": true}, valid["deploy"])
}

func TestBareMetalRAIDConfiguration(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	path := "/nodes/" + node + "/states/raid"
	const disk = `{"logical_disks":[{"raid_level":"1","size_gb":100,"is_root_volume":true}]}`

	wire.send(http.MethodPut, path, disk, http.StatusNoContent)
	stored := wire.states(node)["target_raid_config"]
	level := wire.refused(http.MethodPut, path, `{"logical_disks":[{"raid_level":"9","size_gb":1}]}`, http.StatusBadRequest)
	empty := wire.refused(http.MethodPut, path, `{"disks":[]}`, http.StatusBadRequest)
	properties, _ := wire.send(http.MethodGet, "/drivers/fake-hardware/raid/logical_disk_properties", "", http.StatusOK)

	encoded, err := json.Marshal(stored)
	require.NoError(t, err)
	assert.JSONEq(t, disk, string(encoded))
	assert.Contains(t, level, "RAID config validation error: '9' is not one of")
	assert.Equal(t, "RAID config validation error: 'logical_disks' is a required property", empty)
	assert.Len(t, properties, 10)
}

func TestBareMetalTraits(t *testing.T) {
	wire := newBareMetalWire(t)
	path := "/nodes/" + wire.createNode(`{"driver":"fake-hardware"}`) + "/traits"

	wire.send(http.MethodPut, path, `{"traits":["CUSTOM_B","CUSTOM_A"]}`, http.StatusNoContent)
	wire.send(http.MethodPut, path+"/HW_CPU_X86_VMX", "", http.StatusNoContent)
	listed, _ := wire.send(http.MethodGet, path, "", http.StatusOK)
	wire.send(http.MethodDelete, path+"/CUSTOM_B", "", http.StatusNoContent)
	wire.refused(http.MethodDelete, path+"/CUSTOM_B", "", http.StatusNotFound)
	wire.refused(http.MethodPut, path+"/lower", "", http.StatusBadRequest)
	wire.send(http.MethodDelete, path, "", http.StatusNoContent)
	left, _ := wire.send(http.MethodGet, path, "", http.StatusOK)

	assert.Equal(t, []any{"CUSTOM_A", "CUSTOM_B", "HW_CPU_X86_VMX"}, listed["traits"])
	assert.Empty(t, left["traits"])
}

func TestBareMetalPorts(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware","name":"node-1"}`)
	const address = "52:54:00:aa:bb:cc"
	body := `{"node_uuid":"` + node + `","address":"52:54:00:AA:BB:CC","local_link_connection":` +
		`{"switch_id":"0A:1B:2C:3D:4E:5F","port_id":"eth1"}}`

	port, _ := wire.send(http.MethodPost, "/ports", body, http.StatusCreated)
	path := "/ports/" + port["uuid"].(string)
	duplicate := wire.refused(http.MethodPost, "/ports", body, http.StatusConflict)
	unknown := wire.refused(http.MethodPost, "/ports",
		`{"node_uuid":"6d9f2f0e-0000-4000-8000-000000000001","address":"52:54:00:00:00:01"}`, http.StatusBadRequest)
	link := wire.refused(http.MethodPost, "/ports", `{"node_uuid":"`+node+
		`","address":"52:54:00:00:00:02","local_link_connection":{"switch_id":"x","port_id":"1"}}`, http.StatusBadRequest)
	patched, _ := wire.send(http.MethodPatch, path, `[{"op":"replace","path":"/pxe_enabled","value":false}]`, http.StatusOK)
	byAddress, _ := wire.send(http.MethodGet, "/ports?address="+address, "", http.StatusOK)
	ofNode, _ := wire.send(http.MethodGet, "/nodes/"+node+"/ports?detail=true", "", http.StatusOK)
	byName := wire.refused(http.MethodGet, "/nodes/node-1/ports", "", http.StatusNotFound)
	old, _ := wire.at("1.1").send(http.MethodGet, path, "", http.StatusOK)
	wire.provision(node, "manage")
	wire.provision(node, "provide")
	connected := wire.refused(http.MethodPatch, path,
		`[{"op":"replace","path":"/pxe_enabled","value":true}]`, http.StatusConflict)
	wire.send(http.MethodDelete, path, "", http.StatusNoContent)

	assert.Equal(t, address, port["address"])
	assert.Equal(t, "0a:1b:2c:3d:4e:5f", port["local_link_connection"].(map[string]any)["switch_id"])
	assert.Equal(t, true, port["pxe_enabled"])
	assert.Equal(t, "A port with MAC address "+address+" already exists.", duplicate)
	assert.Equal(t, "Node 6d9f2f0e-0000-4000-8000-000000000001 could not be found.", unknown)
	assert.Equal(t, "Expected a MAC address or OpenFlow datapath ID but received x.", link)
	assert.Equal(t, false, patched["pxe_enabled"])
	require.Len(t, byAddress["ports"], 1)
	assert.Len(t, byAddress["ports"].([]any)[0], 3)
	assert.Equal(t, "Portgroup None could not be found.", byName)
	require.Len(t, ofNode["ports"], 1)
	assert.Equal(t, node, ofNode["ports"].([]any)[0].(map[string]any)["node_uuid"])
	assert.NotContains(t, old, "pxe_enabled")
	assert.Contains(t, connected, "can not have any connectivity attributes")
	assert.Contains(t, connected, "The current state is available.")
}

func TestBareMetalAllocationReservesAMatchingNode(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.availableNode(`,"resource_class":"gold"`)
	wire.send(http.MethodPut, "/nodes/"+node+"/states/power", `{"target":"power off"}`, http.StatusAccepted)
	wire.send(http.MethodPut, "/nodes/"+node+"/traits/CUSTOM_FAST", "", http.StatusNoContent)

	created, _ := wire.send(http.MethodPost, "/allocations",
		`{"resource_class":"gold","name":"job","traits":["CUSTOM_FAST"]}`, http.StatusCreated)
	allocation, _ := wire.send(http.MethodGet, "/allocations/job", "", http.StatusOK)
	reserved, _ := wire.send(http.MethodGet, "/nodes/"+node, "", http.StatusOK)
	ofNode, _ := wire.send(http.MethodGet, "/nodes/"+node+"/allocation", "", http.StatusOK)
	wire.send(http.MethodPost, "/allocations", `{"resource_class":"gold","name":"second"}`, http.StatusCreated)
	second, _ := wire.send(http.MethodGet, "/allocations/second", "", http.StatusOK)
	wire.provision(node, "active")
	active := wire.refused(http.MethodDelete, "/allocations/job", "", http.StatusConflict)
	wire.provision(node, "deleted")
	freed := wire.refused(http.MethodGet, "/allocations/job", "", http.StatusNotFound)
	tooOld := wire.at("1.51").refused(http.MethodGet, "/allocations", "", http.StatusNotFound)

	uuid := created["uuid"].(string)
	assert.Equal(t, "allocating", created["state"])
	assert.Equal(t, "active", allocation["state"])
	assert.Equal(t, node, allocation["node_uuid"])
	assert.Equal(t, uuid, reserved["instance_uuid"])
	assert.Equal(t, uuid, reserved["allocation_uuid"])
	assert.Equal(t, uuid, ofNode["uuid"])
	assert.Equal(t, "error", second["state"])
	assert.Equal(t, "Failed to process allocation "+second["uuid"].(string)+
		": no available nodes match the resource class gold.", second["last_error"])
	assert.Contains(t, active, "because the node is active (and maintenance mode is off)")
	assert.Equal(t, "Allocation job could not be found.", freed)
	assert.Equal(t, "The API version does not allow allocations", tooOld)
}

func TestBareMetalPagesNodes(t *testing.T) {
	wire := newBareMetalWire(t)
	first := wire.createNode(`{"driver":"fake-hardware"}`)
	second := wire.createNode(`{"driver":"fake-hardware"}`)

	page, _ := wire.send(http.MethodGet, "/nodes?limit=1&fields=uuid", "", http.StatusOK)
	rest, _ := wire.send(http.MethodGet, "/nodes?marker="+first, "", http.StatusOK)
	sorting := wire.refused(http.MethodGet, "/nodes?sort_key=extra", "", http.StatusBadRequest)
	limit := wire.refused(http.MethodGet, "/nodes?limit=many", "", http.StatusBadRequest)

	assert.Equal(t, wire.instance.URL+bareMetalPath+"/nodes?sort_key=id&sort_dir=asc&fields=uuid&limit=1&marker="+first,
		page["next"])
	require.Len(t, rest["nodes"], 1)
	assert.Equal(t, second, rest["nodes"].([]any)[0].(map[string]any)["uuid"])
	assert.NotContains(t, rest, "next")
	assert.Equal(t, "The sort_key value extra is an invalid field for sorting", sorting)
	assert.Equal(t, "Expected an integer for limit: many", limit)
}

func TestBareMetalProjectScopeSeesOwnedAndLeasedNodes(t *testing.T) {
	system := newBareMetalWire(t)
	project := system.as(authenticate(t, system.instance).Token())
	admin := system.as(issueAdminToken(t, system.instance, "").ID)
	own, _ := admin.send(http.MethodPost, "/nodes", `{"driver":"fake-hardware","name":"own"}`, http.StatusCreated)
	hidden := system.createNode(`{"driver":"fake-hardware","name":"hidden"}`)

	listed, _ := admin.send(http.MethodGet, "/nodes", "", http.StatusOK)
	all, _ := system.send(http.MethodGet, "/nodes", "", http.StatusOK)
	concealed := admin.refused(http.MethodGet, "/nodes/"+hidden, "", http.StatusNotFound)
	drivers := admin.refused(http.MethodGet, "/drivers", "", http.StatusInternalServerError)
	project.refused(http.MethodPost, "/nodes", `{"driver":"fake-hardware"}`, http.StatusForbidden)

	require.Len(t, listed["nodes"], 1)
	assert.Equal(t, own["uuid"], listed["nodes"].([]any)[0].(map[string]any)["uuid"])
	assert.NotNil(t, own["owner"])
	assert.Len(t, all["nodes"], 2)
	assert.Equal(t, "Node "+hidden+" could not be found.", concealed)
	assert.Contains(t, drivers, "requires a scope of ['system'], request was made with project scope.")
}

func TestBareMetalSystemReaderCannotWrite(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware","driver_info":{"address":"192.0.2.1"}}`)
	user := createGrantUser(t, wire.instance, wire.token, "auditor", "default")
	status, data := keystoneRequest(t, wire.instance, wire.token, http.MethodPut,
		"/system/users/"+user+"/roles/"+readerRoleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	status, token, data := scopedUserToken(t, wire.instance, user, `{"system":{"all":true}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	reader := wire.as(token)

	read, _ := reader.send(http.MethodGet, "/nodes/"+node, "", http.StatusOK)
	reader.refused(http.MethodPut, "/nodes/"+node+"/states/power", `{"target":"power on"}`, http.StatusForbidden)
	reader.refused(http.MethodDelete, "/nodes/"+node, "", http.StatusForbidden)

	assert.Equal(t, node, read["uuid"])
}

func TestBareMetalResetRemovesNodesAndTheHold(t *testing.T) {
	wire := newBareMetalWire(t)
	wire.createNode(`{"driver":"fake-hardware"}`)
	wire.control(http.MethodPut, "/hold-operations")

	status, _, _ := request(t, wire.instance, http.MethodPost, "/_sandstack/reset", "", adminHeaders)
	require.Less(t, status, http.StatusBadRequest)
	fresh := wire.as(issueAdminToken(t, wire.instance, `{"scope":"system"}`).ID)
	listed, _ := fresh.send(http.MethodGet, "/nodes", "", http.StatusOK)
	node := fresh.createNode(`{"driver":"fake-hardware"}`)
	fresh.provision(node, "manage")

	assert.Empty(t, listed["nodes"])
	assert.Equal(t, "manageable", fresh.states(node)["provision_state"])
}

func TestBareMetalUnknownPathsAndMethods(t *testing.T) {
	wire := newBareMetalWire(t)

	unknown, _ := wire.send(http.MethodGet, "/heartbeat", "", http.StatusNotFound)
	method, _ := wire.send(http.MethodPut, "/nodes", "{}", http.StatusMethodNotAllowed)

	assert.JSONEq(t, `{"code":404,"title":"Not Found","description":""}`, unknown["error_message"].(string))
	assert.JSONEq(t, `{"code":405,"title":"Method Not Allowed","description":""}`, method["error_message"].(string))
}

func TestBareMetalManualCleaningRunsKnownSteps(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	path := "/nodes/" + node + "/states/provision"
	wire.provision(node, "manage")

	missing := wire.refused(http.MethodPut, path, `{"target":"clean"}`, http.StatusBadRequest)
	wire.send(http.MethodPut, path,
		`{"target":"clean","clean_steps":[{"interface":"bios","step":"factory_reset"}]}`, http.StatusAccepted)
	cleaned := wire.states(node)
	wire.send(http.MethodPut, path,
		`{"target":"clean","clean_steps":[{"interface":"deploy","step":"polish"}]}`, http.StatusAccepted)
	failed := wire.states(node)
	wire.provision(node, "manage")

	assert.Contains(t, missing, "clean_steps")
	assert.Equal(t, "manageable", cleaned["provision_state"])
	assert.Nil(t, cleaned["last_error"])
	assert.Equal(t, "clean failed", failed["provision_state"])
	assert.Contains(t, failed["last_error"], "polish")
	assert.Equal(t, "manageable", wire.states(node)["provision_state"])
}

func TestBareMetalRescueNeedsAPassword(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.availableNode("")
	path := "/nodes/" + node + "/states/provision"
	wire.provision(node, "active")

	wire.refused(http.MethodPut, path, `{"target":"rescue"}`, http.StatusBadRequest)
	wire.send(http.MethodPut, path, `{"target":"rescue","rescue_password":"pw"}`, http.StatusAccepted)
	rescued := wire.states(node)["provision_state"]
	shown, _ := wire.send(http.MethodGet, "/nodes/"+node, "", http.StatusOK)
	wire.provision(node, "unrescue")

	assert.Equal(t, "rescue", rescued)
	assert.NotEqual(t, "pw", shown["instance_info"].(map[string]any)["rescue_password"])
	assert.Equal(t, "active", wire.states(node)["provision_state"])
}

func TestBareMetalDeletesNodesOnlyInSettledStates(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.availableNode("")
	wire.provision(node, "active")

	refused, _ := wire.send(http.MethodDelete, "/nodes/"+node, "", http.StatusConflict)
	wire.provision(node, "deleted")
	wire.send(http.MethodDelete, "/nodes/"+node, "", http.StatusNoContent)
	gone := wire.refused(http.MethodGet, "/nodes/"+node, "", http.StatusNotFound)

	assert.Contains(t, refused["error_message"], "Can not delete node")
	assert.Equal(t, "Node "+node+" could not be found.", gone)
}

func TestBareMetalFailsAHeldPowerChange(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	wire.control(http.MethodPut, "/hold-operations")
	wire.send(http.MethodPut, "/nodes/"+node+"/states/power", `{"target":"rebooting"}`, http.StatusAccepted)

	held := wire.states(node)
	failed := wire.control(http.MethodPut, "/nodes/"+node+"/fail-operation")
	after := wire.states(node)

	assert.Equal(t, "power on", held["target_power_state"])
	assert.Nil(t, held["power_state"])
	assert.Equal(t, http.StatusNoContent, failed)
	assert.Nil(t, after["target_power_state"])
	assert.Contains(t, after["last_error"], "Failed to change power state to 'power on'")
}

func TestBareMetalRecordsUnsupportedBootModes(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	path := "/nodes/" + node + "/states/boot_mode"

	unknown := wire.refused(http.MethodPut, path, `{"target":"floppy"}`, http.StatusBadRequest)
	wire.send(http.MethodPut, path, `{"target":"uefi"}`, http.StatusAccepted)
	old := wire.at("1.75").refused(http.MethodPut, path, `{"target":"uefi"}`, http.StatusNotFound)

	assert.Equal(t, "Invalid boot mode floppy requested for node. Allowed boot modes are: bios, uefi", unknown)
	assert.Contains(t, wire.states(node)["last_error"], "does not support set_boot_mode")
	assert.Equal(t, "This endpoint is supported starting with the API version 1.76", old)
}

func TestBareMetalLimitsRequestBodies(t *testing.T) {
	wire := newBareMetalWire(t)
	deep := `{"driver":"fake-hardware","extra":` + strings.Repeat(`{"a":`, 25) + "1" + strings.Repeat("}", 26)
	large := `{"driver":"fake-hardware","extra":{"a":"` + strings.Repeat("x", 1<<20) + `"}}`

	nested, _ := wire.send(http.MethodPost, "/nodes", deep, http.StatusBadRequest)
	size, _ := wire.send(http.MethodPost, "/nodes", large, http.StatusRequestEntityTooLarge)

	assert.Equal(t, map[string]any{
		"faultcode":   "Client",
		"faultstring": "Request body JSON is nested too deeply. Please contact the service administrator.",
	}, nested, "the middleware answers without the error_message member")
	assert.Equal(t, map[string]any{
		"faultcode":   "Client",
		"faultstring": "Request body is too large. Please contact the service administrator.",
	}, size)
}

func TestBareMetalConfidentialFieldsFollowTheRole(t *testing.T) {
	system := newBareMetalWire(t)
	member := system.as(authenticate(t, system.instance).Token())
	admin := system.as(issueAdminToken(t, system.instance, "").ID)
	view, _ := admin.send(http.MethodPost, "/nodes", `{"driver":"fake-hardware"}`, http.StatusCreated)
	node := view["uuid"].(string)

	member.refused(http.MethodGet, "/nodes/"+node, "", http.StatusNotFound)
	lessee := fixtureProjectOf(t, system.instance)
	system.send(http.MethodPatch, "/nodes/"+node,
		`[{"op":"add","path":"/lessee","value":"`+lessee+`"}]`, http.StatusOK)
	leased, _ := member.send(http.MethodGet, "/nodes/"+node, "", http.StatusOK)
	member.refused(http.MethodDelete, "/nodes/"+node, "", http.StatusForbidden)

	assert.Contains(t, leased["driver_info"].(map[string]any)["content"], "Redacted")
	assert.Contains(t, leased["reservation"], "Redacted")
	assert.Equal(t, lessee, leased["lessee"])
}

func fixtureProjectOf(t *testing.T, instance *httptest.Server) string {
	t.Helper()
	result, ok := authenticate(t, instance).GetAuthResult().(tokens.CreateResult)
	require.True(t, ok)
	project, err := result.ExtractProject()
	require.NoError(t, err)
	return project.ID
}

func TestBareMetalNodeDriverCannotChangeWithAnEnabledConsole(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)
	wire.send(http.MethodPut, "/nodes/"+node+"/states/console", `{"enabled":true}`, http.StatusAccepted)

	message := wire.refused(http.MethodPatch, "/nodes/"+node,
		`[{"op":"replace","path":"/driver","value":"ipmi"}]`, http.StatusConflict)

	assert.Equal(t, "Node "+node+" can not update the driver while the console is enabled. "+
		"Please stop the console first.", message)
}
