package network

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

// splitBulkCreate returns each item of a collection body wrapped as a single
// create body. bulk is false when the body has no collection member.
func splitBulkCreate(data []byte, collection, resource string) ([][]byte, bool, *neutronError) {
	envelope, err := readObject(data)
	if err != nil {
		return nil, false, nil
	}
	value, bulk := envelope[collection]
	if !bulk {
		return nil, false, nil
	}
	invalid := &neutronError{Type: "HTTPBadRequest", Message: "Body contains invalid data"}
	required := &neutronError{Type: "HTTPBadRequest", Message: "Resources required"}
	if !utf8.Valid(data) {
		return nil, true, invalid
	}
	items, ok := bulkItems(value)
	if !ok {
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
		fields, err := readObject(item)
		if err != nil {
			if !wrappable(item, resource) {
				return nil, true, invalid
			}
			return nil, true, &neutronError{
				Type: "HTTPBadRequest", Message: "Object '" + resource + "' contains invalid data",
			}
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

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L729-L742
func bulkItems(value json.RawMessage) ([]json.RawMessage, bool) {
	var items []json.RawMessage
	if json.Unmarshal(value, &items) == nil {
		return items, items != nil
	}
	var text string
	var object map[string]json.RawMessage
	var keys []string
	switch {
	case json.Unmarshal(value, &text) == nil:
		for _, character := range text {
			keys = append(keys, string(character))
		}
	case json.Unmarshal(value, &object) == nil:
		keys = slices.Sorted(maps.Keys(object))
	}
	for _, key := range keys {
		item, err := json.Marshal(key)
		if err != nil {
			return nil, false
		}
		items = append(items, item)
	}
	return items, len(items) > 0
}

func wrappable(item json.RawMessage, resource string) bool {
	var decoded any
	if json.Unmarshal(item, &decoded) != nil {
		return false
	}
	switch value := decoded.(type) {
	case string:
		return !strings.Contains(value, resource)
	case []any:
		return !slices.Contains(value, any(resource))
	}
	return false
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
