package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	instanceOfOther = "6d9f2f0e-0000-4000-8000-0000000000a1"
	uuidLikeName    = "6d9f2f0e-0000-4000-8000-0000000000a2"
)

func TestBareMetalRootNegotiatesTheMicroversion(t *testing.T) {
	wire := newBareMetalWire(t)
	get := func(path, version string) (int, http.Header, []byte) {
		return request(t, wire.instance, http.MethodGet, path, "", map[string]string{
			"X-Auth-Token": wire.token, "X-OpenStack-Ironic-API-Version": version,
		})
	}

	status, headers, _ := get("/baremetal", "1.50")
	refused, _, _ := get("/baremetal", "2.1")

	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "1.50", headers.Get("X-OpenStack-Ironic-API-Version"))
	assert.Equal(t, http.StatusNotAcceptable, refused)
}

func TestBareMetalServesTheRootWithAJSONSuffix(t *testing.T) {
	wire := newBareMetalWire(t)

	status, _, data := request(t, wire.instance, http.MethodGet, "/baremetal/.json", "", map[string]string{
		"X-Auth-Token": wire.token, "X-OpenStack-Ironic-API-Version": "1.50",
	})

	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, string(data), "OpenStack Ironic API")
}

func TestBareMetalRefusesIntegersThatPythonCannotConvert(t *testing.T) {
	digits := strings.Repeat("9", 5000)

	t.Run("node property", func(t *testing.T) {
		wire := newBareMetalWire(t)

		message := wire.refused(http.MethodPost, "/nodes",
			`{"driver":"fake-hardware","properties":{"local_gb":"`+digits+`"}}`, http.StatusBadRequest)

		assert.Contains(t, message, "should be non-negative integers")
	})
	t.Run("limit", func(t *testing.T) {
		wire := newBareMetalWire(t)

		message := wire.refused(http.MethodGet, "/nodes?limit="+digits, "", http.StatusBadRequest)

		assert.Contains(t, message, "Expected an integer for limit")
	})
}

func TestBareMetalPowerChangeKeepsItsLockWhenAHoldIsAsked(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.availableNode("")
	wire.control(http.MethodPut, "/hold-operations")
	wire.provision(node, "active")
	require.Equal(t, http.StatusNoContent, wire.control(http.MethodPut, "/nodes/"+node+"/await-callback"))
	wire.send(http.MethodPut, "/nodes/"+node+"/states/power", `{"target":"power off"}`, http.StatusAccepted)

	held := wire.control(http.MethodPut, "/nodes/"+node+"/enter-hold")
	shown, _ := wire.send(http.MethodGet, "/nodes/"+node, "", http.StatusOK)

	assert.Equal(t, http.StatusConflict, held)
	assert.Equal(t, "wait call-back", shown["provision_state"])
	assert.Equal(t, "sandstack", shown["reservation"])
}

func TestBareMetalPatchErrorsHideCredentials(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware",
		"driver_info":{"ipmi_password":"hunter2"},"instance_info":{"configdrive":"hunter2"}}`)

	for _, field := range []string{"driver_info", "instance_info"} {
		t.Run(field, func(t *testing.T) {
			message := wire.refused(http.MethodPatch, "/nodes/"+node,
				`[{"op":"add","path":"/`+field+`/absent/key","value":"v"}]`, http.StatusBadRequest)

			assert.Contains(t, message, "member 'absent' not found in ******")
			assert.NotContains(t, message, "hunter2")
		})
	}
}

func TestBareMetalAllocationCannotShareAnInstanceUUID(t *testing.T) {
	setUp := func(t *testing.T) (bareMetalWire, string) {
		wire := newBareMetalWire(t)
		other := wire.createNode(`{"driver":"fake-hardware"}`)
		wire.send(http.MethodPatch, "/nodes/"+other,
			`[{"op":"add","path":"/instance_uuid","value":"`+instanceOfOther+`"}]`, http.StatusOK)
		free := wire.availableNode(`,"resource_class":"gold"`)
		wire.send(http.MethodPut, "/nodes/"+free+"/states/power", `{"target":"power off"}`, http.StatusAccepted)
		return wire, free
	}
	conflict := func(node string) string {
		return "Instance " + instanceOfOther + " is already associated with a node, " +
			"it cannot be associated with this other node " + node
	}

	t.Run("chosen node", func(t *testing.T) {
		wire, free := setUp(t)

		wire.send(http.MethodPost, "/allocations",
			`{"resource_class":"gold","uuid":"`+instanceOfOther+`"}`, http.StatusCreated)
		allocation, _ := wire.send(http.MethodGet, "/allocations/"+instanceOfOther, "", http.StatusOK)
		node, _ := wire.send(http.MethodGet, "/nodes/"+free, "", http.StatusOK)

		assert.Equal(t, "error", allocation["state"])
		assert.Equal(t, "Unexpected exception during allocation: "+conflict(free), allocation["last_error"])
		assert.Nil(t, node["instance_uuid"])
	})
	t.Run("given node", func(t *testing.T) {
		wire, free := setUp(t)
		wire.provision(free, "active")

		message := wire.refused(http.MethodPost, "/allocations",
			`{"node":"`+free+`","uuid":"`+instanceOfOther+`"}`, http.StatusConflict)

		assert.Equal(t, conflict(free), message)
	})
}

func TestBareMetalRefusesNodeNamesThatLookLikeUUIDs(t *testing.T) {
	body := `{"driver":"fake-hardware","name":"` + uuidLikeName + `"}`

	t.Run("create", func(t *testing.T) {
		newBareMetalWire(t).refused(http.MethodPost, "/nodes", body, http.StatusBadRequest)
	})
	t.Run("patch", func(t *testing.T) {
		wire := newBareMetalWire(t)
		node := wire.createNode(`{"driver":"fake-hardware"}`)

		wire.refused(http.MethodPatch, "/nodes/"+node,
			`[{"op":"add","path":"/name","value":"`+uuidLikeName+`"}]`, http.StatusBadRequest)
	})
}

func TestBareMetalRefusesANullSecureBootTarget(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware"}`)

	message := wire.refused(http.MethodPut, "/nodes/"+node+"/states/secure_boot", `{"target":null}`,
		http.StatusBadRequest)

	assert.Equal(t, "Invalid secure_boot None requested for node. Allowed secure_boot states are: True, False) ", message)
}

func TestBareMetalAllocationOfANodeThatCannotBeRead(t *testing.T) {
	t.Run("absent", func(t *testing.T) {
		wire := newBareMetalWire(t)

		message := wire.refused(http.MethodGet, "/nodes/absent/allocation", "", http.StatusBadRequest)

		assert.Equal(t, "Node absent could not be found.", message)
	})
	t.Run("hidden", func(t *testing.T) {
		wire := newBareMetalWire(t)
		node := wire.createNode(`{"driver":"fake-hardware"}`)
		project := wire.as(issueAdminToken(t, wire.instance, "").ID)

		message := project.refused(http.MethodGet, "/nodes/"+node+"/allocation", "", http.StatusNotFound)

		assert.Equal(t, "Resource could not be found.", message)
	})
}

func TestBareMetalPagesFollowAMarkerOutsideTheFilter(t *testing.T) {
	remaining := func(wire bareMetalWire, collection, query string) []string {
		view, _ := wire.send(http.MethodGet, "/"+collection+"?"+query, "", http.StatusOK)
		var uuids []string
		for _, item := range view[collection].([]any) {
			uuids = append(uuids, item.(map[string]any)["uuid"].(string))
		}
		return uuids
	}

	t.Run("nodes", func(t *testing.T) {
		wire := newBareMetalWire(t)
		wire.createNode(`{"driver":"fake-hardware","resource_class":"gold"}`)
		marker := wire.createNode(`{"driver":"fake-hardware","resource_class":"silver"}`)
		last := wire.createNode(`{"driver":"fake-hardware","resource_class":"gold"}`)

		assert.Equal(t, []string{last}, remaining(wire, "nodes", "resource_class=gold&marker="+marker))
	})
	t.Run("ports", func(t *testing.T) {
		wire := newBareMetalWire(t)
		node := wire.createNode(`{"driver":"fake-hardware"}`)
		other := wire.createNode(`{"driver":"fake-hardware"}`)
		createPort := func(node, address string) string {
			port, _ := wire.send(http.MethodPost, "/ports",
				`{"node_uuid":"`+node+`","address":"`+address+`"}`, http.StatusCreated)
			return port["uuid"].(string)
		}
		createPort(node, "52:54:00:00:00:01")
		marker := createPort(other, "52:54:00:00:00:02")
		last := createPort(node, "52:54:00:00:00:03")

		assert.Equal(t, []string{last}, remaining(wire, "ports", "node_uuid="+node+"&marker="+marker))
	})
	t.Run("allocations", func(t *testing.T) {
		wire := newBareMetalWire(t)
		allocate := func(class string) string {
			allocation, _ := wire.send(http.MethodPost, "/allocations",
				`{"resource_class":"`+class+`"}`, http.StatusCreated)
			return allocation["uuid"].(string)
		}
		allocate("gold")
		marker := allocate("silver")
		last := allocate("gold")

		assert.Equal(t, []string{last}, remaining(wire, "allocations", "resource_class=gold&marker="+marker))
	})
}
