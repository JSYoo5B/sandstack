package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

// placementMovesSuite checks what servers hold in Placement through failures
// that other services cause.
type placementMovesSuite struct {
	suite.Suite
	compute   crossServiceSuite
	placement placementCaller
}

func TestPlacementMovesSuite(t *testing.T) {
	suite.Run(t, new(placementMovesSuite))
}

func (s *placementMovesSuite) SetupTest() {
	instance := startPlacementServer(s.T())
	token, projectID := primaryComputeToken(s.T(), instance)
	s.compute = crossServiceSuite{
		instance: instance, clients: newBootClients(s.T(), instance), token: token, projectID: projectID,
		admin: computeRoleToken(s.T(), instance, projectID, "admin"),
	}
	s.compute.SetT(s.T())
	s.placement = placementCaller{t: s.T(), instance: instance, token: s.compute.admin}
}

func (s *placementMovesSuite) consumerType(consumer string) string {
	s.T().Helper()
	var shown struct {
		ConsumerType string `json:"consumer_type"`
	}
	body := s.placement.must(http.StatusOK, http.MethodGet, "1.38", "/allocations/"+consumer, "")
	s.Require().NoError(json.Unmarshal(body, &shown))
	return shown.ConsumerType
}

func (s *placementMovesSuite) resetToActive(serverID string) {
	s.T().Helper()
	status, _, body := computeVersionCall(s.T(), s.compute.instance, s.compute.admin, "2.1", http.MethodPost,
		"/servers/"+serverID+"/action", `{"os-resetState":{"state":"active"}}`)
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
}

var (
	heldByVolumeTiny  = map[string]int{"VCPU": 1, "MEMORY_MB": 512}
	heldByVolumeSmall = map[string]int{"VCPU": 1, "MEMORY_MB": 2048}
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L6337-L6363
func (s *placementMovesSuite) TestFailedResizeGivesTheAllocationBack() {
	serverID := s.compute.boot(`"networks":"none",` + imageRoot("false"))
	s.Equal(map[string]map[string]int{serverID: heldByVolumeTiny}, s.placement.hostConsumers())
	s.Equal("unknown", s.consumerType(serverID))
	s.compute.extend(s.compute.onlyVolume(serverID).VolumeID)

	s.compute.act(serverID, `{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)

	s.Equal("ERROR", s.compute.server(serverID).Status)
	s.Equal(map[string]map[string]int{serverID: heldByVolumeTiny}, s.placement.hostConsumers())
	s.Equal("COMPUTE_INSTANCE", s.consumerType(serverID))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L5588-L5682
func (s *placementMovesSuite) TestFailedRevertLeavesTheMigrationItsAllocation() {
	serverID := s.compute.boot(`"networks":"none",` + imageRoot("false"))
	s.compute.act(serverID, `{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)
	resized := s.placement.hostConsumers()
	s.Require().Len(resized, 2)
	s.compute.extend(s.compute.onlyVolume(serverID).VolumeID)

	s.compute.act(serverID, `{"revertResize":null}`, http.StatusAccepted)

	s.Equal("ERROR", s.compute.server(serverID).Status)
	s.Equal(resized, s.placement.hostConsumers())
	s.Equal(heldByVolumeSmall, resized[serverID])
	s.Equal("unknown", s.consumerType(serverID))
	deleted, _ := s.compute.call("2.1", http.MethodDelete, "/servers/"+serverID, "")
	s.Require().Equal(http.StatusNoContent, deleted)
	delete(resized, serverID)
	s.Equal(resized, s.placement.hostConsumers())
	for migration, held := range resized {
		s.Equal(heldByVolumeTiny, held)
		s.Equal("COMPUTE_MIGRATION", s.consumerType(migration))
	}
}

func (s *placementMovesSuite) TestResetStateLeavesTheMigrationItsAllocation() {
	serverID := s.compute.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
	s.compute.act(serverID, `{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)
	resized := s.placement.hostConsumers()
	s.Require().Len(resized, 2)

	s.resetToActive(serverID)

	s.Equal(resized, s.placement.hostConsumers())
}

func (s *placementMovesSuite) TestUnshelvedServerIsANewConsumer() {
	serverID := s.compute.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
	s.compute.act(serverID, `{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)
	s.compute.act(serverID, `{"revertResize":null}`, http.StatusAccepted)
	s.Equal("COMPUTE_INSTANCE", s.consumerType(serverID))

	s.compute.act(serverID, `{"shelve":null}`, http.StatusAccepted)
	s.compute.act(serverID, `{"unshelve":null}`, http.StatusAccepted)

	s.Equal("unknown", s.consumerType(serverID))
	s.Equal(map[string]int{"VCPU": 1, "MEMORY_MB": 512, "DISK_GB": 1}, s.placement.held(serverID))
}

func (s *placementMovesSuite) aggregates() []string {
	s.T().Helper()
	var shown struct {
		Aggregates []string `json:"aggregates"`
	}
	body := s.placement.must(http.StatusOK, http.MethodGet, "1.39",
		"/resource_providers/"+hypervisorUUID+"/aggregates", "")
	s.Require().NoError(json.Unmarshal(body, &shown))
	return shown.Aggregates
}

func (s *placementMovesSuite) administer(status int, method, path, body string) []byte {
	s.T().Helper()
	actual, _, answer := computeVersionCall(s.T(), s.compute.instance, s.compute.admin, "2.53", method, path, body)
	s.Require().Equal(status, actual, "%s %s: %s", method, path, answer)
	return answer
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/scheduler/client/report.py#L2509-L2620
func (s *placementMovesSuite) TestHostAggregatesAreProviderAggregates() {
	var created struct {
		Aggregate struct {
			UUID string `json:"uuid"`
		} `json:"aggregate"`
	}
	body := s.administer(http.StatusOK, http.MethodPost, "/os-aggregates", `{"aggregate":{"name":"rack"}}`)
	s.Require().NoError(json.Unmarshal(body, &created))
	s.placement.must(http.StatusOK, http.MethodPut, "1.18",
		"/resource_providers/"+hypervisorUUID+"/aggregates", `["`+placementOwner+`"]`)

	s.administer(http.StatusOK, http.MethodPost, "/os-aggregates/1/action", `{"add_host":{"host":"sandstack"}}`)
	added := s.aggregates()
	found := s.placement.must(http.StatusOK, http.MethodGet, "1.39",
		"/resource_providers?member_of="+created.Aggregate.UUID, "")
	s.administer(http.StatusOK, http.MethodPost, "/os-aggregates/1/action", `{"remove_host":{"host":"sandstack"}}`)
	removed := s.aggregates()

	s.ElementsMatch([]string{placementOwner, created.Aggregate.UUID}, added)
	s.Contains(string(found), hypervisorUUID)
	s.Equal([]string{placementOwner}, removed)
}

func (s *placementMovesSuite) TestDeletedComputeServiceRemovesTheProvider() {
	const service = "/os-services/8a4b6c2d-9e1f-4a3b-b5c7-d8e9f0a1b2c3"
	s.administer(http.StatusNoContent, http.MethodDelete, "/servers/"+fixtureServerID, "")
	s.administer(http.StatusNoContent, http.MethodDelete, service, "")

	detail, _ := s.placement.refusal(http.StatusNotFound, http.MethodGet, "1.39",
		"/resource_providers/"+hypervisorUUID, "")
	listed := s.placement.must(http.StatusOK, http.MethodGet, "1.39", "/resource_providers", "")

	s.Contains(detail, "No resource provider with uuid "+hypervisorUUID+" found")
	s.JSONEq(`{"resource_providers":[]}`, string(listed))
}

// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/handlers/reshaper.py
func (s *placementMovesSuite) TestServiceReshapesAProviderTree() {
	s.placement.seed()
	s.placement.must(http.StatusOK, http.MethodPost, "1.39", "/resource_providers",
		`{"name":"child","uuid":"`+placementChild+`","parent_provider_uuid":"`+placementRoot+`"}`)
	s.placement.must(http.StatusNoContent, http.MethodPut, "1.38", "/allocations/"+placementOwner,
		`{"allocations":{"`+placementRoot+`":{"resources":{"VCPU":2,"MEMORY_MB":8}}},"project_id":"project",`+
			`"user_id":"user","consumer_type":"COMPUTE_INSTANCE","consumer_generation":null}`)
	service := s.placement
	service.token = computeRoleToken(s.T(), s.compute.instance, s.compute.projectID, "service")
	reshape := `{"inventories":{` +
		`"` + placementRoot + `":{"resource_provider_generation":2,"inventories":{"MEMORY_MB":{"total":1024}}},` +
		`"` + placementChild + `":{"resource_provider_generation":0,"inventories":{"VCPU":{"total":8}}}},` +
		`"allocations":{"` + placementOwner + `":{"allocations":{` +
		`"` + placementRoot + `":{"resources":{"MEMORY_MB":8}},` +
		`"` + placementChild + `":{"resources":{"VCPU":2}}},"project_id":"project","user_id":"user",` +
		`"consumer_type":"COMPUTE_INSTANCE","consumer_generation":1}}}`

	stale, code := service.refusal(http.StatusConflict, http.MethodPost, "1.39", "/reshaper",
		strings.Replace(reshape, `"resource_provider_generation":0`, `"resource_provider_generation":7`, 1))
	service.must(http.StatusNoContent, http.MethodPost, "1.39", "/reshaper", reshape)

	s.Contains(stale, "resource provider generation conflict")
	s.Equal("placement.concurrent_update", code)
	inventories := s.placement.must(http.StatusOK, http.MethodGet, "1.39",
		"/resource_providers/"+placementChild+"/inventories", "")
	s.JSONEq(`{"resource_provider_generation":3,"inventories":{"VCPU":{"total":8,"reserved":0,"min_unit":1,`+
		`"max_unit":2147483647,"step_size":1,"allocation_ratio":1.0}}}`, string(inventories))
	var held struct {
		Allocations map[string]struct {
			Resources map[string]int `json:"resources"`
		} `json:"allocations"`
		Generation int `json:"consumer_generation"`
	}
	body := s.placement.must(http.StatusOK, http.MethodGet, "1.38", "/allocations/"+placementOwner, "")
	s.Require().NoError(json.Unmarshal(body, &held))
	s.Equal(map[string]int{"MEMORY_MB": 8}, held.Allocations[placementRoot].Resources)
	s.Equal(map[string]int{"VCPU": 2}, held.Allocations[placementChild].Resources)
	s.Equal(2, held.Generation)
}
