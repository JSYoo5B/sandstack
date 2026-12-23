package network

import (
	"encoding/json"
	"errors"
	"net/http"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

// splitBulkCreate returns each item of a collection body wrapped as a single
// create body. bulk is false when the body has no collection member.
func splitBulkCreate(data []byte, collection, resource string) ([][]byte, bool, *neutronError) {
	envelope, err := readUniqueObject(data)
	if err != nil {
		return nil, false, nil
	}
	value, bulk := envelope[collection]
	if !bulk {
		return nil, false, nil
	}
	invalid := &neutronError{Type: "HTTPBadRequest", Message: "Body contains invalid data"}
	required := &neutronError{Type: "HTTPBadRequest", Message: "Resources required"}
	if len(envelope) != 1 || !utf8.Valid(data) {
		return nil, true, invalid
	}
	var items []json.RawMessage
	if err := json.Unmarshal(value, &items); err != nil {
		var decoded any
		if json.Unmarshal(value, &decoded) == nil && emptyPythonValue(decoded) {
			return nil, true, required
		}
		return nil, true, invalid
	}
	if len(items) == 0 {
		return nil, true, required
	}
	bodies := make([][]byte, len(items))
	for i, item := range items {
		fields, err := readUniqueObject(item)
		if err != nil {
			return nil, true, invalid
		}
		if _, wrapped := fields[resource]; !wrapped {
			item, err = json.Marshal(map[string]json.RawMessage{resource: item})
			if err != nil {
				return nil, true, invalid
			}
		}
		bodies[i] = item
	}
	return bodies, true, nil
}

func emptyPythonValue(value any) bool {
	switch v := value.(type) {
	case nil:
		return true
	case bool:
		return !v
	case float64:
		return v == 0
	case string:
		return v == ""
	case map[string]any:
		return len(v) == 0
	}
	return false
}

func (h handler) fitsBulkQuota(w http.ResponseWriter, resource string, owners []string) bool {
	counts := map[string]int{}
	for _, owner := range owners {
		counts[owner]++
	}
	for owner, count := range counts {
		if !h.service.FitsQuota(resource, owner, count) {
			writeError(w, http.StatusConflict, "OverQuota", "Quota exceeded for resources: ['"+resource+"'].")
			return false
		}
	}
	return true
}

func bulkFailedIndex(err error) int {
	var item *app.BulkItemError
	if errors.As(err, &item) {
		return item.Index
	}
	return 0
}

func (h handler) createNetworks(w http.ResponseWriter, r *http.Request, projectID string, bodies [][]byte) {
	plans := make([]networkCreatePlan, len(bodies))
	owners := make([]string, len(bodies))
	for i, data := range bodies {
		plan, ok := h.planNetworkCreate(w, r, projectID, data)
		if !ok {
			return
		}
		plans[i], owners[i] = plan, plan.owner
	}
	if !h.fitsBulkQuota(w, "network", owners) {
		return
	}
	items := make([]app.NetworkBulkItem, len(plans))
	for i, plan := range plans {
		if !h.authorizeNetworkCreate(w, r, plan) {
			return
		}
		items[i] = app.NetworkBulkItem{ProjectID: plan.owner, Request: plan.request()}
	}
	networks, err := h.service.CreateNetworks(items)
	if err != nil {
		writeNetworkCreateError(w, err)
		return
	}
	response := struct {
		Networks []networkBody `json:"networks"`
	}{Networks: make([]networkBody, len(networks))}
	for i, network := range networks {
		response.Networks[i] = h.createdNetworkBody(r, projectID, plans[i], network)
	}
	writeJSON(w, http.StatusCreated, response)
}

func (h handler) createSubnets(w http.ResponseWriter, r *http.Request, projectID string, bodies [][]byte) {
	plans := make([]subnetCreatePlan, len(bodies))
	owners := make([]string, len(bodies))
	for i, data := range bodies {
		plan, ok := h.planSubnetCreate(w, r, projectID, data)
		if !ok {
			return
		}
		plans[i], owners[i] = plan, plan.owner
	}
	if !h.fitsBulkQuota(w, "subnet", owners) {
		return
	}
	items := make([]app.SubnetBulkItem, len(plans))
	for i, plan := range plans {
		if !h.authorizeSubnetCreate(w, r, plan) {
			return
		}
		items[i] = app.SubnetBulkItem{ProjectID: plan.owner, NetworkID: plan.params.networkID, Options: plan.options}
	}
	subnets, err := h.service.CreateSubnets(items)
	if err != nil {
		writeSubnetCreateError(w, plans[bulkFailedIndex(err)].params.networkID, err)
		return
	}
	response := struct {
		Subnets []subnetBody `json:"subnets"`
	}{Subnets: make([]subnetBody, len(subnets))}
	for i, subnet := range subnets {
		response.Subnets[i] = h.presentSubnet(r, subnet)
	}
	writeJSON(w, http.StatusCreated, response)
}

func (h handler) createPorts(w http.ResponseWriter, r *http.Request, projectID string, bodies [][]byte) {
	plans := make([]portCreatePlan, len(bodies))
	owners := make([]string, len(bodies))
	for i, data := range bodies {
		plan, ok := h.planPortCreate(w, r, projectID, data)
		if !ok {
			return
		}
		plans[i], owners[i] = plan, plan.owner
	}
	if !h.fitsBulkQuota(w, "port", owners) {
		return
	}
	items := make([]app.PortBulkItem, len(plans))
	for i, plan := range plans {
		if !h.authorizePortCreate(w, r, plan) {
			return
		}
		items[i] = app.PortBulkItem{ProjectID: plan.owner, NetworkID: plan.params.networkID, Request: plan.request()}
	}
	ports, err := h.service.CreatePorts(items)
	if err != nil {
		writePortCreateError(w, plans[bulkFailedIndex(err)].params, err)
		return
	}
	response := struct {
		Ports []portBody `json:"ports"`
	}{Ports: make([]portBody, len(ports))}
	for i, port := range ports {
		response.Ports[i] = h.describePortFor(h.policyCaller(r), port)
	}
	writeJSON(w, http.StatusCreated, response)
}
