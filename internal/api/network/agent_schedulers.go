package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

// readSchedulerBody reads the one identifier of a scheduling request. Neutron
// decodes the body before its policy check and reads the identifier after it,
// failing with an internal error on a body without one.
func (h handler) readSchedulerBody(w http.ResponseWriter, r *http.Request, action, key string) (string, bool) {
	data, err := io.ReadAll(r.Body)
	var body any
	if err == nil && len(data) > 0 {
		err = json.Unmarshal(data, &body)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "MalformedRequestBody", "Malformed request body: Cannot understand JSON.")
		return "", false
	}
	if !h.authorizeScheduler(w, r, action) {
		return "", false
	}
	object, _ := body.(map[string]any)
	id, ok := object[key].(string)
	if !ok {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
		return "", false
	}
	return id, true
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
