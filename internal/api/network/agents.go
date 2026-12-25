package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	agentsPath = Path + "/agents"
	// Neutron serializes the agent timestamps with Python's str.
	agentTimeLayout = "2006-01-02 15:04:05"
)

var agentFields = []string{
	"id", "agent_type", "binary", "topic", "host", "admin_state_up", "created_at", "started_at",
	"heartbeat_timestamp", "description", "alive", "configurations", "availability_zone",
}

type agentBody struct {
	ID               string         `json:"id"`
	AgentType        string         `json:"agent_type"`
	Binary           string         `json:"binary"`
	Topic            string         `json:"topic"`
	Host             string         `json:"host"`
	AdminStateUp     bool           `json:"admin_state_up"`
	CreatedAt        string         `json:"created_at"`
	StartedAt        string         `json:"started_at"`
	HeartbeatAt      string         `json:"heartbeat_timestamp"`
	Description      *string        `json:"description"`
	Alive            bool           `json:"alive"`
	Configurations   map[string]any `json:"configurations"`
	AvailabilityZone string         `json:"availability_zone"`
}

func describeAgent(agent domain.Agent) agentBody {
	stamp := func(at time.Time) string { return at.UTC().Format(agentTimeLayout) }
	return agentBody{
		ID: agent.ID, AgentType: agent.Type, Binary: agent.Binary, Topic: agent.Topic, Host: agent.Host,
		AdminStateUp: !agent.AdminDown, CreatedAt: stamp(agent.CreatedAt), StartedAt: stamp(agent.StartedAt),
		HeartbeatAt: stamp(agent.HeartbeatAt), Description: agent.Description, Alive: true,
		Configurations: agent.Configurations, AvailabilityZone: agent.AvailabilityZone,
	}
}

func (h handler) registerAgents(router chi.Router) {
	router.Get(agentsPath, h.withProject(h.listAgents))
	router.Post(agentsPath, h.withProject(h.createAgent))
	router.Get(agentsPath+"/{agentID}", h.withProject(h.showAgent))
	router.Put(agentsPath+"/{agentID}", h.withProject(h.updateAgent))
	router.Delete(agentsPath+"/{agentID}", h.withProject(h.deleteAgent))
	h.registerDHCPScheduler(router)
	h.registerL3Scheduler(router)
}

// timestampMatches compares a filter with the displayed time.
func timestampMatches(values []string, at string) bool {
	return len(values) == 0 || slices.Contains(values, at)
}

func (h handler) listAgents(w http.ResponseWriter, r *http.Request, _ string) {
	query, err := webob.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The agent list query is malformed.")
		return
	}
	if rejectInvalidFilters(w, r.URL.RawQuery, agentFields...) {
		return
	}
	adminStates, err := parseNativeBooleanFilters(query["admin_state_up"])
	if err != nil {
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
		return
	}
	// The plugin converts only the first alive value and filters the page.
	alive := query["alive"]
	var aliveStates []bool
	if len(alive) > 0 {
		if aliveStates, err = parseNativeBooleanFilters(alive[:1]); err != nil {
			writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
			return
		}
	}
	options, ok := parseLegacyListOptions(w, query, agentSortKeys...)
	if !ok {
		return
	}
	page := h.service.ListAgentsPage(app.AgentListFilter{
		IDs: query["id"], Types: query["agent_type"], Binaries: query["binary"], Topics: query["topic"],
		Hosts: query["host"], AvailabilityZones: query["availability_zone"],
		Descriptions: query["description"], AdminStates: adminStates,
	}, options)
	var shown []string
	response := struct {
		Agents []any      `json:"agents"`
		Links  []pageLink `json:"agents_links,omitempty"`
	}{Agents: []any{}}
	fields := requestedFields(query)
	if h.policyCaller(r).allowed("get_agent", policy.Target{}) {
		for _, agent := range page.Items {
			body := describeAgent(agent)
			// Upstream compares the JSON configuration column with the filter
			// list, which no agent matches.
			if len(query["configurations"]) > 0 || (len(aliveStates) > 0 && aliveStates[0] != body.Alive) ||
				!timestampMatches(query["created_at"], body.CreatedAt) ||
				!timestampMatches(query["started_at"], body.StartedAt) ||
				!timestampMatches(query["heartbeat_timestamp"], body.HeartbeatAt) {
				continue
			}
			shown = append(shown, agent.ID)
			response.Agents = append(response.Agents, selectFields(body, fields))
		}
	}
	response.Links = h.shownLinks(r, agentsPath, shown)
	writeJSON(w, http.StatusOK, response)
}

// Neutron validates and authorizes an agent create before its plugin refuses it.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/agent.py#L58-L66
func (h handler) createAgent(w http.ResponseWriter, r *http.Request, _ string) {
	data, ok := readCreateBody(w, r, "agent")
	if !ok {
		return
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(data, &body); err != nil {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", "Body contains invalid data")
		return
	}
	attributes, names, err := readOrderedObject(body["agent"])
	if err != nil || attributes == nil {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", "Object 'agent' contains invalid data")
		return
	}
	for _, name := range names {
		message := "Unrecognized attribute(s) '" + name + "'"
		if slices.Contains(agentFields, name) {
			message = "Attribute '" + name + "' not allowed in POST"
		}
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", message)
		return
	}
	if !h.policyCaller(r).authorizeCreate(w, "create_agent", nil, policy.Target{}) {
		return
	}
	writeError(w, http.StatusBadRequest, "BadRequest",
		"Bad agents request: Agent creation using API is not supported..")
}

func (h handler) showAgent(w http.ResponseWriter, r *http.Request, _ string) {
	agentID := pathParam(r, "agentID")
	agent, err := h.service.GetAgent(agentID)
	if err != nil {
		writeAgentError(w, agentID, err)
		return
	}
	if !h.policyCaller(r).authorizeShow(w, "get_agent", policy.Target{}) {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Agent any `json:"agent"`
	}{Agent: selectFields(describeAgent(agent), requestedFields(webob.Query(r.URL.RawQuery)))})
}

func (h handler) authorizeAgentChange(w http.ResponseWriter, r *http.Request, agentID, action string) bool {
	if _, err := h.service.GetAgent(agentID); err != nil {
		writeAgentError(w, agentID, err)
		return false
	}
	return h.policyCaller(r).authorizeChange(w, action, "get_agent", nil, policy.Target{})
}

func parseUpdateAgent(data []byte) (app.AgentUpdate, error) {
	attributes, requestErr := readResourceAttributes(data, "agent", agentFields)
	if requestErr != nil {
		return app.AgentUpdate{}, requestErr
	}
	for _, field := range agentFields {
		if field != "admin_state_up" && field != "description" && attributes.has(field) {
			return app.AgentUpdate{}, attributes.rejectReadOnly(field)
		}
	}
	var changes app.AgentUpdate
	if requestErr := attributes.boolean("admin_state_up", &changes.AdminStateUp); requestErr != nil {
		return app.AgentUpdate{}, requestErr
	}
	raw, found := attributes.fields["description"]
	if !found {
		return changes, nil
	}
	changes.SetDescription = true
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return changes, nil
	}
	description, err := parseDescription(json.RawMessage(raw))
	changes.Description = description
	return changes, err
}

func (h handler) updateAgent(w http.ResponseWriter, r *http.Request, _ string) {
	data, ok := readCreateBody(w, r, "agent")
	if !ok {
		return
	}
	changes, err := parseUpdateAgent(data)
	if err != nil {
		var requestErr *resourceRequestError
		if errors.As(err, &requestErr) {
			writeResourceRequestError(w, requestErr)
		} else {
			writeDescriptionError(w, err)
		}
		return
	}
	w, ifMatch, ok := refuseRevisionMatch(w, r, "agents")
	if !ok {
		return
	}
	agentID := pathParam(r, "agentID")
	if !h.authorizeAgentChange(w, r, agentID, "update_agent") {
		return
	}
	agent, err := h.service.UpdateAgent(agentID, changes, ifMatch)
	if err != nil {
		writeAgentError(w, agentID, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agent": describeAgent(agent)})
}

func (h handler) deleteAgent(w http.ResponseWriter, r *http.Request, _ string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	w, ifMatch, ok := refuseRevisionMatch(w, r, "agents")
	if !ok {
		return
	}
	agentID := pathParam(r, "agentID")
	if !h.authorizeAgentChange(w, r, agentID, "delete_agent") {
		return
	}
	if err := h.service.DeleteAgent(agentID, ifMatch); err != nil {
		writeAgentError(w, agentID, err)
		return
	}
	writeNoContent(w)
}

func writeAgentError(w http.ResponseWriter, agentID string, err error) {
	if errors.Is(err, app.ErrAgentNotFound) {
		writeError(w, http.StatusNotFound, "AgentNotFound", fmt.Sprintf("Agent %s could not be found.", agentID))
		return
	}
	writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
		"Request Failed: internal server error while processing your request.")
}
