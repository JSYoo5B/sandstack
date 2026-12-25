package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
)

func (s *placementMovesSuite) createFlavor(id, specs string) {
	s.T().Helper()
	s.administer(http.StatusOK, http.MethodPost, "/flavors",
		`{"flavor":{"id":"`+id+`","name":"`+id+`","ram":1024,"vcpus":2,"disk":10}}`)
	s.administer(http.StatusOK, http.MethodPost, "/flavors/"+id+"/os-extra_specs", `{"extra_specs":`+specs+`}`)
}

func (s *placementMovesSuite) offer(class string) {
	s.T().Helper()
	host := "/resource_providers/" + hypervisorUUID
	s.placement.must(http.StatusCreated, http.MethodPut, "1.39", "/resource_classes/"+class, "")
	var shown struct {
		Generation json.Number `json:"generation"`
	}
	s.Require().NoError(json.Unmarshal(s.placement.must(http.StatusOK, http.MethodGet, "1.39", host, ""), &shown))
	s.placement.must(http.StatusCreated, http.MethodPost, "1.39", host+"/inventories",
		`{"resource_provider_generation":`+shown.Generation.String()+`,"resource_class":"`+class+`","total":4}`)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/scheduler/utils.py#L155-L199
func (s *placementMovesSuite) TestServersHoldTheResourcesOfExtraSpecs() {
	s.offer("CUSTOM_GPU")
	s.createFlavor("gpu", `{"resources:VCPU":"0","resources:MEMORY_MB":"0","resources:DISK_GB":"0",
		"resources:CUSTOM_GPU":"1"}`)
	s.createFlavor("gpus", `{"resources:MEMORY_MB":"256","resources1:CUSTOM_GPU":"1","resources2:CUSTOM_GPU":"2"}`)
	gpu := map[string]int{"CUSTOM_GPU": 1}
	gpus := map[string]int{"VCPU": 2, "MEMORY_MB": 256, "DISK_GB": 10, "CUSTOM_GPU": 3}
	status, body := s.compute.call("2.37", http.MethodPost, "/servers",
		`{"server":{"name":"guest","flavorRef":"gpu","networks":"none","imageRef":"`+fixtureImageID+`"}}`)
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	var serverID string
	s.Require().NoError(json.Unmarshal(decodeComputeObject(s.T(), body, "server")["id"], &serverID))
	resize := `{"resize":{"flavorRef":"gpus"}}`
	s.Equal(map[string]map[string]int{serverID: gpu}, s.placement.hostConsumers())

	s.compute.act(serverID, resize, http.StatusAccepted)
	resized := s.placement.hostConsumers()
	s.compute.act(serverID, `{"revertResize":null}`, http.StatusAccepted)
	reverted := s.placement.hostConsumers()
	s.compute.act(serverID, resize, http.StatusAccepted)
	s.compute.act(serverID, `{"confirmResize":null}`, http.StatusNoContent)
	confirmed := s.placement.hostConsumers()
	s.compute.act(serverID, `{"shelve":null}`, http.StatusAccepted)
	shelved := s.placement.hostConsumers()
	s.compute.act(serverID, `{"unshelve":null}`, http.StatusAccepted)
	unshelved := s.placement.hostConsumers()
	deleted, _ := s.compute.call("2.1", http.MethodDelete, "/servers/"+serverID, "")

	s.Require().Len(resized, 2)
	s.Equal(gpus, resized[serverID])
	delete(resized, serverID)
	for _, held := range resized {
		s.Equal(gpu, held)
	}
	s.Equal(map[string]map[string]int{serverID: gpu}, reverted)
	s.Equal(map[string]map[string]int{serverID: gpus}, confirmed)
	s.Empty(shelved)
	s.Equal(map[string]map[string]int{serverID: gpus}, unshelved)
	s.Equal(http.StatusNoContent, deleted)
	s.Empty(s.placement.hostConsumers())
}

// Nova finds no host for these servers. Placement cannot store an allocation
// without an inventory.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/allocation.py#L216-L227
func (s *placementMovesSuite) TestServersDoNotHoldWhatTheHostLacks() {
	s.createFlavor("mixed", `{"resources:CUSTOM_GPU":"1"}`)
	s.createFlavor("only", `{"resources:VCPU":"0","resources:MEMORY_MB":"0","resources:DISK_GB":"0",
		"resources:CUSTOM_GPU":"1"}`)
	serverID := s.compute.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)

	s.compute.act(serverID, `{"resize":{"flavorRef":"mixed"}}`, http.StatusAccepted)
	s.compute.act(serverID, `{"confirmResize":null}`, http.StatusNoContent)
	mixed := s.placement.held(serverID)
	s.compute.act(serverID, `{"resize":{"flavorRef":"only"}}`, http.StatusAccepted)
	s.compute.act(serverID, `{"confirmResize":null}`, http.StatusNoContent)
	only := s.placement.must(http.StatusOK, http.MethodGet, "1.39", "/allocations/"+serverID, "")

	s.Equal(map[string]int{"VCPU": 2, "MEMORY_MB": 1024, "DISK_GB": 10}, mixed)
	s.JSONEq(`{"allocations":{}}`, strings.TrimSpace(string(only)))
	s.Equal("ACTIVE", s.compute.server(serverID).Status)
}
