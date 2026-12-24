package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// Neutron's scheduler controllers return the plugin's agents without removing
// the attributes that its agent resource hides.
type hostingAgentBody struct {
	agentBody
	ResourceVersions  map[string]any `json:"resource_versions"`
	ResourcesSynced   *bool          `json:"resources_synced"`
	HAChassisPriority *int           `json:"ha_chassis_priority"`
}

func describeHostingAgents(agents []domain.Agent) []hostingAgentBody {
	bodies := []hostingAgentBody{}
	for _, agent := range agents {
		bodies = append(bodies, hostingAgentBody{agentBody: describeAgent(agent), ResourceVersions: map[string]any{}})
	}
	return bodies
}

func (h handler) registerDHCPScheduler(router chi.Router) {
	bindings := agentsPath + "/{agentID}/dhcp-networks"
	router.Get(bindings, h.withProject(h.listDHCPAgentNetworks))
	router.Post(bindings, h.withProject(h.addDHCPAgentNetwork))
	router.Delete(bindings+"/{networkID}", h.withProject(h.removeDHCPAgentNetwork))
	router.Get(Path+"/networks/{networkID}/dhcp-agents", h.withProject(h.listNetworkDHCPAgents))
}

func (h handler) authorizeScheduler(w http.ResponseWriter, r *http.Request, action string) bool {
	return h.policyCaller(r).authorizeCreate(w, action, nil, policy.Target{})
}

// decodeSchedulerBody decodes the body of a scheduling request and checks its
// policy. Neutron decodes the body first, and its controller cannot be called
// without one.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/resource.py#L69-L99
func (h handler) decodeSchedulerBody(w http.ResponseWriter, r *http.Request, action string) (map[string]any, bool) {
	data, err := io.ReadAll(r.Body)
	if err == nil && len(data) == 0 {
		writeInternalError(w)
		return nil, false
	}
	var body any
	if err == nil {
		err = json.Unmarshal(data, &body)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "MalformedRequestBody", "Malformed request body: Cannot understand JSON.")
		return nil, false
	}
	if !h.authorizeScheduler(w, r, action) {
		return nil, false
	}
	object, ok := body.(map[string]any)
	if !ok {
		writeInternalError(w)
		return nil, false
	}
	return object, true
}

// readSchedulerBody reads the one identifier of a scheduling request. Neutron
// reads it after the policy check, failing with an internal error on a body
// without one.
func (h handler) readSchedulerBody(w http.ResponseWriter, r *http.Request, action, key string) (string, bool) {
	object, ok := h.decodeSchedulerBody(w, r, action)
	if !ok {
		return "", false
	}
	id, ok := object[key].(string)
	if !ok {
		writeInternalError(w)
		return "", false
	}
	return id, true
}

func writeInternalError(w http.ResponseWriter) {
	writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
		"Request Failed: internal server error while processing your request.")
}

func (h handler) listDHCPAgentNetworks(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorizeScheduler(w, r, "get_dhcp-networks") {
		return
	}
	agentID := pathParam(r, "agentID")
	networks, err := h.service.ListDHCPAgentNetworks(agentID)
	if err != nil {
		writeAgentError(w, agentID, err)
		return
	}
	caller := h.policyCaller(r)
	bodies := []networkBody{}
	for _, network := range networks {
		target, _ := h.service.NetworkTarget(projectID, network.ID)
		bodies = append(bodies, h.describeNetwork(network, projectID, caller, target))
	}
	writeJSON(w, http.StatusOK, map[string]any{"networks": bodies})
}

func (h handler) addDHCPAgentNetwork(w http.ResponseWriter, r *http.Request, _ string) {
	networkID, ok := h.readSchedulerBody(w, r, "create_dhcp-network", "network_id")
	if !ok {
		return
	}
	agentID := pathParam(r, "agentID")
	if err := h.service.AddNetworkToDHCPAgent(agentID, networkID); err != nil {
		writeDHCPSchedulerError(w, agentID, networkID, err)
		return
	}
	writeJSON(w, http.StatusCreated, nil)
}

func (h handler) removeDHCPAgentNetwork(w http.ResponseWriter, r *http.Request, _ string) {
	if !h.authorizeScheduler(w, r, "delete_dhcp-network") {
		return
	}
	agentID, networkID := pathParam(r, "agentID"), pathParam(r, "networkID")
	if err := h.service.RemoveNetworkFromDHCPAgent(agentID, networkID); err != nil {
		writeDHCPSchedulerError(w, agentID, networkID, err)
		return
	}
	writeNoContent(w)
}

func (h handler) listNetworkDHCPAgents(w http.ResponseWriter, r *http.Request, _ string) {
	if !h.authorizeScheduler(w, r, "get_dhcp-agents") {
		return
	}
	agents := h.service.ListNetworkDHCPAgents(pathParam(r, "networkID"))
	writeJSON(w, http.StatusOK, map[string]any{"agents": describeHostingAgents(agents)})
}

func (h handler) registerL3Scheduler(router chi.Router) {
	bindings := agentsPath + "/{agentID}/l3-routers"
	router.Get(bindings, h.withProject(h.listL3AgentRouters))
	router.Post(bindings, h.withProject(h.addL3AgentRouter))
	router.Put(bindings+"/{routerID}", h.withProject(h.updateL3AgentRouter))
	router.Delete(bindings+"/{routerID}", h.withProject(h.removeL3AgentRouter))
	router.Get(Path+"/routers/{routerID}/l3-agents", h.withProject(h.listRouterL3Agents))
}

func (h handler) listL3AgentRouters(w http.ResponseWriter, r *http.Request, _ string) {
	if !h.authorizeScheduler(w, r, "get_l3-routers") {
		return
	}
	agentID := pathParam(r, "agentID")
	routers, err := h.service.ListL3AgentRouters(agentID)
	if err != nil {
		writeL3SchedulerError(w, agentID, "", nil, err)
		return
	}
	bodies := []routerBody{}
	for _, router := range routers {
		bodies = append(bodies, h.describeRouter(router, h.policyCaller(r)))
	}
	writeJSON(w, http.StatusOK, map[string]any{"routers": bodies})
}

// readHAChassisPriority reads a priority, which Neutron neither converts nor
// validates before it compares the value with the allowed range.
func readHAChassisPriority(w http.ResponseWriter, body map[string]any) (*int, bool) {
	value, found := body["ha_chassis_priority"]
	if !found || value == nil {
		return nil, true
	}
	number, ok := value.(float64)
	switch {
	case ok && (number < app.LowestHAChassisPriority || number > app.HighestHAChassisPriority):
		writeL3SchedulerError(w, "", "", nil, app.ErrInvalidHAChassisPriority)
	case !ok || number != math.Trunc(number):
		writeInternalError(w)
	default:
		priority := int(number)
		return &priority, true
	}
	return nil, false
}

func (h handler) addL3AgentRouter(w http.ResponseWriter, r *http.Request, _ string) {
	body, ok := h.decodeSchedulerBody(w, r, "create_l3-router")
	if !ok {
		return
	}
	routerID, ok := body["router_id"].(string)
	if !ok {
		writeInternalError(w)
		return
	}
	priority, ok := readHAChassisPriority(w, body)
	if !ok {
		return
	}
	agentID := pathParam(r, "agentID")
	if err := h.service.AddRouterToL3Agent(agentID, routerID, priority); err != nil {
		writeL3SchedulerError(w, agentID, routerID, priority, err)
		return
	}
	writeJSON(w, http.StatusCreated, nil)
}

// updateL3AgentRouter changes only a chassis priority. Neutron looks up neither
// the agent nor the router for a request without one.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/ovn_l3/plugin.py#L654-L681
func (h handler) updateL3AgentRouter(w http.ResponseWriter, r *http.Request, _ string) {
	body, ok := h.decodeSchedulerBody(w, r, "update_l3-router")
	if !ok {
		return
	}
	priority, ok := readHAChassisPriority(w, body)
	if !ok {
		return
	}
	if priority != nil {
		agentID, routerID := pathParam(r, "agentID"), pathParam(r, "routerID")
		if err := h.service.SetRouterPriority(agentID, routerID, *priority); err != nil {
			writeL3SchedulerError(w, agentID, routerID, priority, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, nil)
}

func (h handler) removeL3AgentRouter(w http.ResponseWriter, r *http.Request, _ string) {
	if !h.authorizeScheduler(w, r, "delete_l3-router") {
		return
	}
	agentID, routerID := pathParam(r, "agentID"), pathParam(r, "routerID")
	if err := h.service.RemoveRouterFromL3Agent(agentID, routerID); err != nil {
		writeL3SchedulerError(w, agentID, routerID, nil, err)
		return
	}
	writeNoContent(w)
}

func (h handler) listRouterL3Agents(w http.ResponseWriter, r *http.Request, _ string) {
	if !h.authorizeScheduler(w, r, "get_l3-agents") {
		return
	}
	agents := []hostingAgentBody{}
	for _, host := range h.service.ListRouterL3Agents(pathParam(r, "routerID")) {
		agents = append(agents, hostingAgentBody{
			agentBody: describeAgent(host.Agent), ResourceVersions: map[string]any{}, HAChassisPriority: &host.Priority,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": agents})
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/l3agentscheduler.py#L163-L215
func writeL3SchedulerError(w http.ResponseWriter, agentID, routerID string, priority *int, err error) {
	switch {
	case errors.Is(err, app.ErrRouterNotFound):
		writeError(w, http.StatusNotFound, "RouterNotFound",
			fmt.Sprintf("Router %s could not be found", routerID))
	case errors.Is(err, app.ErrInvalidL3Agent):
		writeError(w, http.StatusNotFound, "InvalidL3Agent",
			fmt.Sprintf("Agent %s is not a L3 Agent or has been disabled", agentID))
	case errors.Is(err, app.ErrRouterHosted):
		writeError(w, http.StatusConflict, "RouterHostedByL3Agent",
			fmt.Sprintf("The router %s has been already hosted by the L3 Agent %s.", routerID, agentID))
	case errors.Is(err, app.ErrRouterNotHostedByAgent):
		writeError(w, http.StatusConflict, "RouterNotHostedByL3Agent",
			fmt.Sprintf("The router %s is not hosted by the L3 Agent %s.", routerID, agentID))
	case errors.Is(err, app.ErrInvalidHAChassisPriority):
		writeError(w, http.StatusBadRequest, "InvalidHAChassisPriority",
			fmt.Sprintf("HA Chassis priority must be between %d and %d",
				app.LowestHAChassisPriority, app.HighestHAChassisPriority))
	case errors.Is(err, app.ErrHAChassisPriorityTaken) && priority != nil:
		writeError(w, http.StatusConflict, "HAChassisPriorityAlreadyAssigned",
			fmt.Sprintf("HA Chassis priority %d is already assigned", *priority))
	default:
		writeInternalError(w)
	}
}

func writeDHCPSchedulerError(w http.ResponseWriter, agentID, networkID string, err error) {
	switch {
	case errors.Is(err, app.ErrNetworkNotFound):
		writeNetworkNotFound(w, networkID)
	case errors.Is(err, app.ErrInvalidDHCPAgent):
		writeError(w, http.StatusNotFound, "InvalidDHCPAgent",
			fmt.Sprintf("Agent %s is not a valid DHCP Agent or has been disabled.", agentID))
	case errors.Is(err, app.ErrNetworkHosted):
		writeError(w, http.StatusConflict, "NetworkHostedByDHCPAgent",
			fmt.Sprintf("The network %s has been already hosted by the DHCP Agent %s.", networkID, agentID))
	case errors.Is(err, app.ErrNetworkNotHostedByAgent):
		writeError(w, http.StatusConflict, "NetworkNotHostedByDhcpAgent",
			fmt.Sprintf("The network %s is not hosted by the DHCP Agent %s.", networkID, agentID))
	default:
		writeAgentError(w, agentID, err)
	}
}
