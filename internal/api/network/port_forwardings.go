package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const portForwardingResource = "port_forwarding"

var portForwardingFields = []string{
	"id", "external_port", "internal_port", "internal_ip_address", "protocol", "internal_port_id",
	"description", "external_port_range", "internal_port_range", "project_id", "tenant_id",
}

var portForwardingProtocols = []string{"dccp", "icmp", "ipv6-icmp", "sctp", "tcp", "udp"}

type portForwardingBody struct {
	ID                string          `json:"id"`
	ExternalPort      json.RawMessage `json:"external_port,omitempty"`
	InternalPort      json.RawMessage `json:"internal_port,omitempty"`
	ExternalPortRange string          `json:"external_port_range"`
	InternalPortRange string          `json:"internal_port_range"`
	InternalIP        string          `json:"internal_ip_address"`
	Protocol          string          `json:"protocol"`
	InternalPortID    string          `json:"internal_port_id"`
	Description       string          `json:"description"`

	*portForwardingParentBody
}

type portForwardingParentBody struct {
	FloatingIPID      string `json:"floatingip_id"`
	FloatingIPAddress string `json:"floating_ip_address"`
	RouterID          string `json:"router_id"`

	standardAttributesBody
}

type portForwardingResponse struct {
	PortForwarding portForwardingBody `json:"port_forwarding"`
}

// Neutron leaves the single port of a longer range unloaded, so reads omit it.
func portValue(ports domain.PortRange) json.RawMessage {
	if port := ports.Single(); port != 0 {
		return json.RawMessage(strconv.Itoa(port))
	}
	return nil
}

func describePortForwarding(forwarding domain.PortForwarding) portForwardingBody {
	return portForwardingBody{
		ID: forwarding.ID, InternalIP: forwarding.InternalIP.String(), Protocol: forwarding.Protocol,
		ExternalPort:      portValue(forwarding.ExternalPorts),
		InternalPort:      portValue(forwarding.InternalPorts),
		ExternalPortRange: forwarding.ExternalPorts.String(),
		InternalPortRange: forwarding.InternalPorts.String(),
		InternalPortID:    forwarding.InternalPortID, Description: forwarding.Description,
	}
}

// The create response keeps the null defaults of the unset single ports.
func describeCreatedPortForwarding(forwarding domain.PortForwarding) portForwardingBody {
	body := describePortForwarding(forwarding)
	if body.ExternalPort == nil {
		body.ExternalPort = json.RawMessage("null")
	}
	if body.InternalPort == nil {
		body.InternalPort = json.RawMessage("null")
	}
	return body
}

// describeBulkPortForwarding keeps the object fields that Neutron's emulated
// bulk creation does not filter out.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L402-L414
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/objects/port_forwarding.py#L48-L66
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/objects/extensions/standardattributes.py
func (h handler) describeBulkPortForwarding(forwarding domain.PortForwarding) portForwardingBody {
	body := describeCreatedPortForwarding(forwarding)
	address, routerID, created := h.service.PortForwardingParent(forwarding.FloatingIPID)
	body.portForwardingParentBody = &portForwardingParentBody{
		FloatingIPID: forwarding.FloatingIPID, FloatingIPAddress: address, RouterID: routerID,
		standardAttributesBody: describeStandardAttributes(created),
	}
	return body
}

type exposedPortForwarding struct {
	ID             string          `json:"id"`
	ExternalPort   json.RawMessage `json:"external_port,omitempty"`
	InternalPort   json.RawMessage `json:"internal_port,omitempty"`
	InternalIP     string          `json:"internal_ip_address"`
	Protocol       string          `json:"protocol"`
	InternalPortID string          `json:"internal_port_id"`
}

func (h handler) exposedPortForwardings(floatingIPID string) []exposedPortForwarding {
	forwardings := h.service.FloatingIPPortForwardings(floatingIPID)
	exposed := make([]exposedPortForwarding, len(forwardings))
	for i, forwarding := range forwardings {
		exposed[i] = exposedPortForwarding{
			ID:           forwarding.ID,
			ExternalPort: portValue(forwarding.ExternalPorts),
			InternalPort: portValue(forwarding.InternalPorts),
			InternalIP:   forwarding.InternalIP.String(), Protocol: forwarding.Protocol,
			InternalPortID: forwarding.InternalPortID,
		}
	}
	return exposed
}

func (h handler) registerPortForwardings(router chi.Router) {
	collection := Path + "/floatingips/{floatingIPID}/port_forwardings"
	router.Get(collection, h.withProject(h.listPortForwardings))
	router.Post(collection, h.withProject(h.createPortForwarding))
	router.Get(collection+"/{portForwardingID}", h.withProject(h.showPortForwarding))
	router.Put(collection+"/{portForwardingID}", h.withProject(h.updatePortForwarding))
	router.Delete(collection+"/{portForwardingID}", h.withProject(h.deletePortForwarding))
}

func (a resourceAttributes) portNumber(field string, target *app.PortNumber) *resourceRequestError {
	raw, found := a.fields[field]
	if !found {
		return nil
	}
	target.Set = true
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil
	}
	value, ok := pythonInteger(raw)
	if !ok {
		return invalidAttribute(field, fmt.Sprintf("'%s' is not an integer", pythonText(raw)))
	}
	if value < 1 {
		return invalidAttribute(field, fmt.Sprintf("'%d' is too small - must be at least '1'", value))
	}
	if value > 65535 {
		return invalidAttribute(field, fmt.Sprintf("'%d' is too large - must be no larger than '65535'", value))
	}
	target.Value = value
	return nil
}

func (a resourceAttributes) portRange(field string, target *app.PortRangeRequest) *resourceRequestError {
	raw, found := a.fields[field]
	if !found {
		return nil
	}
	target.Set = true
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil
	}
	text := pythonText(raw)
	parts := strings.Split(text, ":")
	if len(parts) > 2 || slices.Contains(parts, "") {
		return invalidAttribute(field, "Port range must be two integers separated by a colon")
	}
	ports := make([]int, len(parts))
	for i, part := range parts {
		port, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || port < 0 || port > 65535 {
			return invalidAttribute(field, "Invalid port: "+part)
		}
		if port == 0 {
			return invalidAttribute(field, "Invalid port: "+part+", the port must be in the range [1, 65535]")
		}
		ports[i] = port
	}
	target.Range = domain.PortRange{Start: ports[0], End: ports[len(ports)-1]}
	if target.Range.Start > target.Range.End {
		return invalidAttribute(field, "First port in a port range must be lower than the second port")
	}
	var quoted string
	target.Text, target.Numeric = text, json.Unmarshal(raw, &quoted) != nil
	return nil
}

func convertProtocol(raw json.RawMessage) (string, *resourceRequestError) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "None", nil
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return "", invalidResourceInput("Input value %s must be string type", pythonText(raw))
	}
	if slices.Contains(portForwardingProtocols, strings.ToLower(text)) {
		return text, nil
	}
	number, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || number < 0 || number > 255 {
		return "", invalidResourceInput("IP protocol '%s' is not supported. "+
			"Only protocol names and their integer representation (0 to 255) are supported", text)
	}
	return text, nil
}

func parsePortForwardingChanges(attributes resourceAttributes) (app.PortForwardingUpdate, *resourceRequestError) {
	var changes app.PortForwardingUpdate
	if err := attributes.portNumber("external_port", &changes.ExternalPort); err != nil {
		return changes, err
	}
	if err := attributes.portNumber("internal_port", &changes.InternalPort); err != nil {
		return changes, err
	}
	if raw, found := attributes.fields["internal_ip_address"]; found {
		address, reason := parseIPAddressValue(raw)
		if reason != "" {
			return changes, invalidAttribute("internal_ip_address", reason)
		}
		changes.InternalIP = address
	}
	if raw, found := attributes.fields["protocol"]; found {
		protocol, err := convertProtocol(raw)
		if err != nil {
			return changes, err
		}
		if !slices.Contains(portForwardingProtocols, protocol) {
			return changes, invalidAttribute("protocol", protocol+" is not in valid_values")
		}
		changes.Protocol = &protocol
	}
	if raw, found := attributes.fields["internal_port_id"]; found {
		var text string
		if json.Unmarshal(raw, &text) != nil || !uuids.IsLike(text) {
			return changes, invalidAttribute("internal_port_id", fmt.Sprintf("'%s' is not a valid UUID", pythonText(raw)))
		}
		text = strings.ToLower(text)
		changes.InternalPortID = &text
	}
	if attributes.has("description") {
		changes.Description = new(string)
		if err := attributes.longDescription(changes.Description); err != nil {
			return changes, err
		}
	}
	if err := attributes.portRange("external_port_range", &changes.ExternalRange); err != nil {
		return changes, err
	}
	if err := attributes.portRange("internal_port_range", &changes.InternalRange); err != nil {
		return changes, err
	}
	return changes, nil
}

func (h handler) readPortForwarding(
	w http.ResponseWriter, r *http.Request, projectID string, data []byte,
) (resourceAttributes, bool) {
	attributes, requestErr := readResourceAttributes(data, portForwardingResource, portForwardingFields)
	if requestErr == nil {
		var ownership requestOwnership
		if ownership, requestErr = attributes.ownership(); requestErr == nil && !h.policyCaller(r).admin() {
			_, requestErr = h.policyCaller(r).resourceOwner(projectID, ownership)
		}
	}
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return resourceAttributes{}, false
	}
	return attributes, true
}

func (c policyCaller) forwardingScope(projectID string) app.PortForwardingScope {
	return app.PortForwardingScope{ProjectID: projectID, AllProjects: c.global}
}

func (h handler) planPortForwardingCreate(
	w http.ResponseWriter, r *http.Request, projectID string, data []byte,
) (app.PortForwardingUpdate, bool) {
	attributes, ok := h.readPortForwarding(w, r, projectID, data)
	if !ok {
		return app.PortForwardingUpdate{}, false
	}
	if attributes.has("id") {
		writeResourceRequestError(w, badResourceRequest("Attribute '%s' not allowed in POST", "id"))
		return app.PortForwardingUpdate{}, false
	}
	requestErr := attributes.require("internal_ip_address", "protocol", "internal_port_id")
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return app.PortForwardingUpdate{}, false
	}
	ownership, requestErr := attributes.ownership()
	if requestErr == nil {
		requestErr = ownership.checkValue()
	}
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return app.PortForwardingUpdate{}, false
	}
	values, requestErr := parsePortForwardingChanges(attributes)
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return app.PortForwardingUpdate{}, false
	}
	return values, true
}

func portForwardingCreate(values app.PortForwardingUpdate) app.PortForwardingCreate {
	request := app.PortForwardingCreate{
		PortForwardingPorts: values.PortForwardingPorts, InternalIP: values.InternalIP,
		Protocol: *values.Protocol, InternalPortID: *values.InternalPortID,
	}
	if values.Description != nil {
		request.Description = *values.Description
	}
	return request
}

func (h handler) createPortForwarding(w http.ResponseWriter, r *http.Request, projectID string) {
	floatingIPID := pathParam(r, "floatingIPID")
	caller := h.policyCaller(r)
	serveCreate(h, w, r, createSteps[app.PortForwardingUpdate, domain.PortForwarding, portForwardingBody]{
		label:      "port forwarding",
		resource:   portForwardingResource,
		collection: "port_forwardings",
		plan: func(data []byte) (app.PortForwardingUpdate, bool) {
			return h.planPortForwardingCreate(w, r, projectID, data)
		},
		authorize: func(app.PortForwardingUpdate) bool {
			target, found := h.service.PortForwardingParentTarget(floatingIPID)
			if !found {
				target = policy.Target{"ext_parent:project_id": projectID}
			}
			return caller.authorizeCreate(w, "create_floatingip_port_forwarding", nil, target)
		},
		create: func(values app.PortForwardingUpdate) (domain.PortForwarding, error) {
			return h.service.CreatePortForwarding(
				caller.forwardingScope(projectID), floatingIPID, portForwardingCreate(values))
		},
		createAll: func(plans []app.PortForwardingUpdate) ([]domain.PortForwarding, error) {
			requests := make([]app.PortForwardingCreate, len(plans))
			for i, values := range plans {
				requests[i] = portForwardingCreate(values)
			}
			return h.service.CreatePortForwardings(caller.forwardingScope(projectID), floatingIPID, requests)
		},
		fail: func(values app.PortForwardingUpdate, _ domain.PortForwarding, err error) {
			writePortForwardingError(w, floatingIPID, "", values.InternalPortID, err)
		},
		describe: func(_ app.PortForwardingUpdate, forwarding domain.PortForwarding) portForwardingBody {
			return describeCreatedPortForwarding(forwarding)
		},
		describeBulk: func(_ app.PortForwardingUpdate, forwarding domain.PortForwarding) portForwardingBody {
			return h.describeBulkPortForwarding(forwarding)
		},
	})
}

func (h handler) showPortForwarding(w http.ResponseWriter, r *http.Request, projectID string) {
	floatingIPID, id := pathParam(r, "floatingIPID"), pathParam(r, "portForwardingID")
	caller := h.policyCaller(r)
	forwarding, err := h.service.GetPortForwarding(caller.forwardingScope(projectID), floatingIPID, id)
	if err != nil {
		writePortForwardingError(w, floatingIPID, id, nil, err)
		return
	}
	target, _ := h.service.PortForwardingParentTarget(floatingIPID)
	if !caller.authorizeShow(w, "get_floatingip_port_forwarding", target) {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		PortForwarding any `json:"port_forwarding"`
	}{PortForwarding: selectFields(describePortForwarding(forwarding), requestedFields(webob.Query(r.URL.RawQuery)))})
}

func (h handler) authorizePortForwardingChange(
	w http.ResponseWriter, r *http.Request, projectID, floatingIPID, id, action string,
) (app.PortForwardingScope, bool) {
	caller := h.policyCaller(r)
	scope := caller.forwardingScope(projectID)
	if _, err := h.service.GetPortForwarding(scope, floatingIPID, id); err != nil {
		writePortForwardingError(w, floatingIPID, id, nil, err)
		return scope, false
	}
	target, _ := h.service.PortForwardingParentTarget(floatingIPID)
	return scope, caller.authorizeChange(w, action, "get_floatingip_port_forwarding", nil, target)
}

func (h handler) updatePortForwarding(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "port forwarding")
	if !ok {
		return
	}
	attributes, ok := h.readPortForwarding(w, r, projectID, data)
	if !ok {
		return
	}
	if attributes.has("tenant_id") {
		attributes.fields["project_id"] = attributes.fields["tenant_id"]
	}
	if requestErr := attributes.rejectReadOnly("id", "project_id"); requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return
	}
	changes, requestErr := parsePortForwardingChanges(attributes)
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return
	}
	floatingIPID, id := pathParam(r, "floatingIPID"), pathParam(r, "portForwardingID")
	scope, ok := h.authorizePortForwardingChange(w, r, projectID, floatingIPID, id, "update_floatingip_port_forwarding")
	if !ok {
		return
	}
	w, ifMatch, ok := refuseRevisionMatch(w, r, "port_forwardings")
	if !ok {
		return
	}
	forwarding, err := h.service.UpdatePortForwarding(scope, floatingIPID, id, changes, ifMatch)
	if err != nil {
		writePortForwardingError(w, floatingIPID, id, changes.InternalPortID, err)
		return
	}
	writeJSON(w, http.StatusOK, portForwardingResponse{PortForwarding: describePortForwarding(forwarding)})
}

func (h handler) deletePortForwarding(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	floatingIPID, id := pathParam(r, "floatingIPID"), pathParam(r, "portForwardingID")
	scope, ok := h.authorizePortForwardingChange(w, r, projectID, floatingIPID, id, "delete_floatingip_port_forwarding")
	if !ok {
		return
	}
	w, ifMatch, ok := refuseRevisionMatch(w, r, "port_forwardings")
	if !ok {
		return
	}
	if err := h.service.DeletePortForwarding(scope, floatingIPID, id, ifMatch); err != nil {
		writePortForwardingError(w, floatingIPID, id, nil, err)
		return
	}
	writeNoContent(w)
}

var portForwardingFilters = []string{
	"id", "external_port", "external_port_range", "protocol", "internal_port_id", "description",
}

// parsePortForwardingFilter converts the filter values as the API layer does
// and reports a port range that the plugin fails to read.
func parsePortForwardingFilter(
	rawQuery string, query url.Values,
) (filter app.PortForwardingListFilter, unreadable bool, _ *resourceRequestError) {
	for _, key := range webob.QueryNames(rawQuery) {
		switch key {
		case "id":
			filter.IDs = query[key]
		case "description":
			filter.Descriptions = query[key]
		case "internal_port_id":
			filter.InternalPortIDs = query[key]
		case "external_port_range":
			starts, ends, ok := portRangeFilter(query[key][0])
			if !ok {
				unreadable = true
			} else if !query.Has("external_port") {
				filter.ExternalStarts, filter.ExternalEnds = starts, ends
			}
		case "external_port":
			ports := make([]int, len(query[key]))
			for i, value := range query[key] {
				ports[i] = filterPort(value)
			}
			filter.ExternalStarts, filter.ExternalEnds = ports, ports
		case "protocol":
			for _, value := range query[key] {
				encoded, _ := json.Marshal(value)
				protocol, err := convertProtocol(encoded)
				if err != nil {
					return filter, false, err
				}
				filter.Protocols = append(filter.Protocols, protocol)
			}
		}
	}
	return filter, unreadable, nil
}

// filterPort returns a port that no entry holds for a value that is not one.
func filterPort(value string) int {
	port, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return -1
	}
	return port
}

func portRangeFilter(value string) ([]int, []int, bool) {
	start, end, found := strings.Cut(value, ":")
	if !found {
		if _, err := strconv.ParseUint(value, 10, 32); err != nil {
			return nil, nil, false
		}
		end = start
	}
	if strings.Contains(end, ":") {
		return nil, nil, false
	}
	return []int{filterPort(start)}, []int{filterPort(end)}, true
}

func parsePortForwardingOrder(query url.Values) (app.PortForwardingListOrder, *resourceRequestError) {
	empty := func(value string) bool { return value == "" }
	keys := slices.DeleteFunc(slices.Clone(query["sort_key"]), empty)
	directions := slices.DeleteFunc(slices.Clone(query["sort_dir"]), empty)
	var order app.PortForwardingListOrder
	if len(keys) != len(directions) {
		return order, badResourceRequest("The number of sort_keys and sort_dirs must be same")
	}
	var absent, invalid []string
	for _, key := range keys {
		if !slices.Contains([]string{"id", "external_port", "external_port_range", "protocol", "internal_port_id"}, key) {
			absent = append(absent, key)
		}
	}
	if len(absent) > 0 {
		return order, badResourceRequest("%s is invalid attribute for sort_keys", pythonStringList(absent))
	}
	for _, direction := range directions {
		if direction != "asc" && direction != "desc" {
			invalid = append(invalid, direction)
		}
	}
	if len(invalid) > 0 {
		return order, badResourceRequest("%s is invalid value for sort_dirs, valid value is 'asc' and 'desc'",
			pythonStringList(invalid))
	}
	for i, key := range keys {
		order.Keys = append(order.Keys, app.PortForwardingSortKey{Key: key, Descending: directions[i] == "desc"})
	}
	return order, nil
}

func (h handler) listPortForwardings(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := webob.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The port forwarding list query is malformed.")
		return
	}
	filter, unreadable, requestErr := parsePortForwardingFilter(r.URL.RawQuery, query)
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return
	}
	if rejectInvalidFilters(w, r.URL.RawQuery, portForwardingFilters...) {
		return
	}
	order, requestErr := parsePortForwardingOrder(query)
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return
	}
	options, err := parsePageOptions(query)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	floatingIPID := pathParam(r, "floatingIPID")
	caller := h.policyCaller(r)
	page, err := h.service.ListPortForwardingsPage(
		caller.forwardingScope(projectID), floatingIPID, filter, order, options)
	if err != nil {
		writePortForwardingError(w, floatingIPID, "", nil, err)
		return
	}
	if writePortForwardingQueryError(w, unreadable, order) {
		return
	}
	var shown []string
	response := struct {
		PortForwardings []any      `json:"port_forwardings"`
		Links           []pageLink `json:"port_forwardings_links,omitempty"`
	}{
		PortForwardings: []any{},
	}
	target, _ := h.service.PortForwardingParentTarget(floatingIPID)
	if caller.allowed("get_floatingip_port_forwarding", target) {
		fields := requestedFields(query)
		for _, forwarding := range page.Items {
			shown = append(shown, forwarding.ID)
			response.PortForwardings = append(response.PortForwardings,
				selectFields(describePortForwarding(forwarding), fields))
		}
	}
	response.Links = h.shownLinks(r, Path+"/floatingips/"+url.PathEscape(floatingIPID)+"/port_forwardings", shown)
	writeJSON(w, http.StatusOK, response)
}

// An unreadable port range and sort keys without a database column fail only
// after the floating IP is found.
func writePortForwardingQueryError(
	w http.ResponseWriter, unreadable bool, order app.PortForwardingListOrder,
) bool {
	if unreadable {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
		return true
	}
	for _, key := range order.Keys {
		if key.Key != "id" && key.Key != "protocol" {
			writeError(w, http.StatusBadRequest, "BadRequest",
				"Bad portforwardings request: '"+key.Key+"' is an invalid attribute for sort key.")
			return true
		}
	}
	return false
}

func forwardingFixedIPs(fixedIPs []domain.FixedIP) string {
	entries := make([]string, len(fixedIPs))
	for i, fixedIP := range fixedIPs {
		entries[i] = "{'subnet_id': '" + fixedIP.SubnetID + "', 'ip_address': '" + fixedIP.Address.String() + "'}"
	}
	return "[" + strings.Join(entries, ", ") + "]"
}

func forwardingConflictValues(conflict *app.PortForwardingConflictError) string {
	address := func(value netip.Addr) string { return "'" + value.String() + "'" }
	number := func(port int) string {
		if port == 0 {
			return "None"
		}
		return strconv.Itoa(port)
	}
	protocol := ""
	if conflict.Protocol != "" {
		protocol = ", 'protocol': '" + conflict.Protocol + "'"
	}
	switch {
	case conflict.FloatingIPID != "":
		return "{'floatingip_id': '" + conflict.FloatingIPID + "', 'external_port': " +
			number(conflict.ExternalPort) + protocol + "}"
	case conflict.InternalPortID == "":
		return "{'floating_ip_address': " + address(conflict.FloatingAddress) +
			", 'external_port': " + number(conflict.ExternalPort) + "}"
	}
	return "{'internal_port_id': '" + conflict.InternalPortID + "', 'internal_ip_address': " +
		address(conflict.InternalIP) + ", 'internal_port': " + number(conflict.InternalPort) + protocol + "}"
}

func writePortForwardingError(
	w http.ResponseWriter, floatingIPID, id string, internalPortID *string, err error,
) {
	var associated *app.PortForwardingAssociatedError
	var noIPv4 *app.PortForwardingNoIPv4Error
	var mismatch *app.PortForwardingIPMismatchError
	var unreachable *app.PortForwardingUnreachableError
	var collision *app.PortForwardingCollisionError
	var internalIP *app.PortForwardingInternalIPError
	var conflict *app.PortForwardingConflictError
	bad := func(message string) {
		writeError(w, http.StatusBadRequest, "BadRequest", "Bad port_forwarding request: "+message+".")
	}
	switch {
	case errors.Is(err, app.ErrPortForwardingNotFound):
		writeError(w, http.StatusNotFound, "PortForwardingNotFound",
			fmt.Sprintf("Port Forwarding %s could not be found.", id))
	case errors.Is(err, app.ErrFloatingIPNotFound):
		writeError(w, http.StatusNotFound, "FloatingIPNotFound",
			fmt.Sprintf("Floating IP %s could not be found.", floatingIPID))
	case errors.Is(err, app.ErrPortNotFound) && internalPortID != nil:
		writeError(w, http.StatusNotFound, "PortNotFound",
			fmt.Sprintf("Port %s could not be found.", *internalPortID))
	case errors.As(err, &associated):
		writeError(w, http.StatusConflict, "FloatingIPPortAlreadyAssociated", associated.Error())
	case errors.As(err, &noIPv4):
		bad("Requested internal port " + noIPv4.PortID + " must allocate an IPv4 address at least.")
	case errors.As(err, &mismatch):
		bad("Requested internal IP address " + mismatch.Address.String() +
			" is not suitable for internal neutron port " + mismatch.PortID +
			", as its fixed_ips are " + forwardingFixedIPs(mismatch.FixedIPs))
	case errors.As(err, &unreachable):
		bad("External network " + unreachable.NetworkID + " is not reachable from subnet " + unreachable.SubnetID +
			". Cannot set Port forwarding for port " + unreachable.PortID +
			" with Floating IP " + unreachable.FloatingIPID)
	case errors.Is(err, app.ErrPortForwardingRelation):
		bad("Invalid ranges of internal and/or external ports. " +
			"The relation between internal and external ports must be N-N or 1-N")
	case errors.As(err, &collision):
		bad(collision.Error())
	case errors.As(err, &internalIP):
		bad("The internal IP does not correspond to an address on the internal port, which has fixed_ips " +
			forwardingFixedIPs(internalIP.FixedIPs))
	case errors.As(err, &conflict):
		prefix := "Another port forwarding entry with the same attributes already exists, conflicting values are "
		if conflict.Protocol != "" {
			prefix = "A duplicate port forwarding entry with same attributes already exists, conflicting values are "
		}
		bad(prefix + forwardingConflictValues(conflict))
	default:
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
	}
}
