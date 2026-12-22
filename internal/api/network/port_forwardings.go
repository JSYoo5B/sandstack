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
)

const portForwardingResource = "port_forwarding"

var portForwardingFields = []string{
	"id", "external_port", "internal_port", "internal_ip_address", "protocol", "internal_port_id",
	"description", "project_id", "tenant_id",
}

var portForwardingProtocols = []string{"dccp", "icmp", "ipv6-icmp", "sctp", "tcp", "udp"}

type portForwardingBody struct {
	ID             string `json:"id"`
	ExternalPort   int    `json:"external_port"`
	InternalPort   int    `json:"internal_port"`
	InternalIP     string `json:"internal_ip_address"`
	Protocol       string `json:"protocol"`
	InternalPortID string `json:"internal_port_id"`
	Description    string `json:"description"`
}

type portForwardingResponse struct {
	PortForwarding portForwardingBody `json:"port_forwarding"`
}

func describePortForwarding(forwarding domain.PortForwarding) portForwardingBody {
	return portForwardingBody{
		ID: forwarding.ID, ExternalPort: forwarding.ExternalPort, InternalPort: forwarding.InternalPort,
		InternalIP: forwarding.InternalIP.String(), Protocol: forwarding.Protocol,
		InternalPortID: forwarding.InternalPortID, Description: forwarding.Description,
	}
}

type exposedPortForwarding struct {
	ID             string `json:"id"`
	ExternalPort   int    `json:"external_port"`
	InternalPort   int    `json:"internal_port"`
	InternalIP     string `json:"internal_ip_address"`
	Protocol       string `json:"protocol"`
	InternalPortID string `json:"internal_port_id"`
}

func (h handler) exposedPortForwardings(floatingIPID string) []exposedPortForwarding {
	forwardings := h.service.FloatingIPPortForwardings(floatingIPID)
	exposed := make([]exposedPortForwarding, len(forwardings))
	for i, forwarding := range forwardings {
		exposed[i] = exposedPortForwarding{
			ID: forwarding.ID, ExternalPort: forwarding.ExternalPort, InternalPort: forwarding.InternalPort,
			InternalIP: forwarding.InternalIP.String(), Protocol: forwarding.Protocol,
			InternalPortID: forwarding.InternalPortID,
		}
	}
	return exposed
}

func (h handler) registerPortForwardings(router chi.Router) {
	collection := Path + "/floatingips/{floatingIPID}/port_forwardings"
	router.Get(collection, h.withProject(h.listPortForwardings))
	router.Post(collection, h.withProject(h.createPortForwarding))
	router.Get(collection+"/{portForwardingID}", h.withProject(withFieldsQuery(h.showPortForwarding)))
	router.Put(collection+"/{portForwardingID}", h.withProject(h.updatePortForwarding))
	router.Delete(collection+"/{portForwardingID}", h.withProject(h.deletePortForwarding))
}

func convertPort(raw json.RawMessage) (int, *resourceRequestError) {
	value, ok := pythonInteger(raw)
	if !ok {
		return 0, invalidResourceInput("'%s' is not an integer", pythonText(raw))
	}
	return value, nil
}

func (a resourceAttributes) portNumber(field string, target **int) *resourceRequestError {
	raw, found := a.fields[field]
	if !found {
		return nil
	}
	value, err := convertPort(raw)
	if err != nil {
		return err
	}
	if value < 1 {
		return invalidAttribute(field, fmt.Sprintf("'%d' is too small - must be at least '1'", value))
	}
	if value > 65535 {
		return invalidAttribute(field, fmt.Sprintf("'%d' is too large - must be no larger than '65535'", value))
	}
	*target = &value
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
		if json.Unmarshal(raw, &text) != nil || !resourceUUIDPattern.MatchString(text) {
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
	return changes, nil
}

func (h handler) readPortForwarding(
	w http.ResponseWriter, r *http.Request, projectID string,
) (resourceAttributes, bool) {
	data, ok := readCreateBody(w, r, "port forwarding")
	if !ok {
		return resourceAttributes{}, false
	}
	attributes, requestErr := readResourceAttributes(data, portForwardingResource, portForwardingFields)
	if requestErr == nil {
		var ownership requestOwnership
		if ownership, requestErr = attributes.ownership(); requestErr == nil {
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

func (h handler) createPortForwarding(w http.ResponseWriter, r *http.Request, projectID string) {
	attributes, ok := h.readPortForwarding(w, r, projectID)
	if !ok {
		return
	}
	if attributes.has("id") {
		writeResourceRequestError(w, badResourceRequest("Attribute '%s' not allowed in POST", "id"))
		return
	}
	requestErr := attributes.require(
		"external_port", "internal_port", "internal_ip_address", "protocol", "internal_port_id")
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return
	}
	values, requestErr := parsePortForwardingChanges(attributes)
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return
	}
	floatingIPID := pathParam(r, "floatingIPID")
	caller := h.policyCaller(r)
	target, found := h.service.PortForwardingParentTarget(floatingIPID)
	if !found {
		target = policy.Target{"ext_parent:project_id": projectID}
	}
	if !caller.authorizeCreate(w, "create_floatingip_port_forwarding", nil, target) {
		return
	}
	description := ""
	if values.Description != nil {
		description = *values.Description
	}
	forwarding, err := h.service.CreatePortForwarding(caller.forwardingScope(projectID), floatingIPID,
		app.PortForwardingCreate{
			ExternalPort: *values.ExternalPort, InternalPort: *values.InternalPort, InternalIP: values.InternalIP,
			Protocol: *values.Protocol, InternalPortID: *values.InternalPortID, Description: description,
		})
	if err != nil {
		writePortForwardingError(w, floatingIPID, "", values.InternalPortID, err)
		return
	}
	writeJSON(w, http.StatusCreated, portForwardingResponse{PortForwarding: describePortForwarding(forwarding)})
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
	}{PortForwarding: selectFields(describePortForwarding(forwarding), requestedFields(r.URL.Query()))})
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
	attributes, ok := h.readPortForwarding(w, r, projectID)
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
	forwarding, err := h.service.UpdatePortForwarding(scope, floatingIPID, id, changes)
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
	if err := h.service.DeletePortForwarding(scope, floatingIPID, id); err != nil {
		writePortForwardingError(w, floatingIPID, id, nil, err)
		return
	}
	writeNoContent(w)
}

// parsePortForwardingFilter converts the filter values as the API layer does
// and returns the keys that the plugin or its object refuses.
func parsePortForwardingFilter(
	rawQuery string, query url.Values,
) (app.PortForwardingListFilter, []string, *resourceRequestError) {
	var filter app.PortForwardingListFilter
	var refused []string
	for _, key := range orderedQueryKeys(rawQuery) {
		switch key {
		case "fields", "sort_key", "sort_dir", "limit", "marker", "page_reverse":
		case "id":
			filter.IDs = query[key]
		case "description":
			filter.Descriptions = query[key]
		case "internal_port_id":
			filter.InternalPortIDs = query[key]
		case "external_port":
			for _, value := range query[key] {
				encoded, _ := json.Marshal(value)
				port, err := convertPort(encoded)
				if err != nil {
					return filter, nil, err
				}
				filter.ExternalPorts = append(filter.ExternalPorts, port)
			}
		case "protocol":
			for _, value := range query[key] {
				encoded, _ := json.Marshal(value)
				protocol, err := convertProtocol(encoded)
				if err != nil {
					return filter, nil, err
				}
				filter.Protocols = append(filter.Protocols, protocol)
			}
		default:
			refused = append(refused, key)
		}
	}
	return filter, refused, nil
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
		if !slices.Contains([]string{"id", "external_port", "protocol", "internal_port_id"}, key) {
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
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The port forwarding list query is malformed.")
		return
	}
	filter, refused, requestErr := parsePortForwardingFilter(r.URL.RawQuery, query)
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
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
	if writePortForwardingQueryError(w, refused, order) {
		return
	}
	response := struct {
		PortForwardings []any      `json:"port_forwardings"`
		Links           []pageLink `json:"port_forwardings_links,omitempty"`
	}{
		PortForwardings: []any{},
		Links: h.pageLinks(r, Path+"/floatingips/"+url.PathEscape(floatingIPID)+"/port_forwardings",
			page.PageLinks),
	}
	target, _ := h.service.PortForwardingParentTarget(floatingIPID)
	if caller.allowed("get_floatingip_port_forwarding", target) {
		fields := requestedFields(query)
		for _, forwarding := range page.Items {
			response.PortForwardings = append(response.PortForwardings,
				selectFields(describePortForwarding(forwarding), fields))
		}
	}
	writeJSON(w, http.StatusOK, response)
}

// Refused filters and sort keys without a database column fail only after the
// floating IP is found.
func writePortForwardingQueryError(
	w http.ResponseWriter, refused []string, order app.PortForwardingListOrder,
) bool {
	for _, key := range refused {
		switch key {
		case "internal_ip_address", "internal_port":
			writeError(w, http.StatusBadRequest, "PortForwardingNotSupportFilterField",
				fmt.Sprintf("Port Forwarding filter %s is not supported.", key))
			return true
		case "floatingip_id":
			writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
				"Request Failed: internal server error while processing your request.")
			return true
		}
	}
	if len(refused) > 0 {
		writeResourceRequestError(w,
			invalidResourceInput("'%s' is not supported for filtering", strings.Join(refused, ", ")))
		return true
	}
	for _, key := range order.Keys {
		if key.Key == "external_port" || key.Key == "internal_port_id" {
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
	if conflict.InternalPortID == "" {
		return "{'floating_ip_address': " + address(conflict.FloatingAddress) +
			", 'external_port': " + strconv.Itoa(conflict.ExternalPort) + "}"
	}
	values := "{'internal_port_id': '" + conflict.InternalPortID + "', 'internal_ip_address': " +
		address(conflict.InternalIP) + ", 'internal_port': " + strconv.Itoa(conflict.InternalPort)
	if conflict.Protocol != "" {
		values += ", 'protocol': '" + conflict.Protocol + "'"
	}
	return values + "}"
}

func writePortForwardingError(
	w http.ResponseWriter, floatingIPID, id string, internalPortID *string, err error,
) {
	var binding *app.PortForwardingBindingError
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
	case errors.As(err, &binding):
		writeError(w, http.StatusConflict, "PortHasBindingFloatingIP", binding.Error())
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
