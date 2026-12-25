package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

var errInvalidFloatingIPRequest = errors.New("expected one floatingip object with valid fields")

type floatingIPFieldError struct {
	message string
}

func (e floatingIPFieldError) Error() string {
	return e.message
}

type floatingIPBody struct {
	ID                 string                  `json:"id"`
	ProjectID          string                  `json:"project_id"`
	TenantID           string                  `json:"tenant_id"`
	Description        string                  `json:"description"`
	FloatingNetworkID  string                  `json:"floating_network_id"`
	FloatingIPAddress  string                  `json:"floating_ip_address"`
	RouterID           *string                 `json:"router_id"`
	PortID             *string                 `json:"port_id"`
	FixedIPAddress     *string                 `json:"fixed_ip_address"`
	Status             string                  `json:"status"`
	Tags               []string                `json:"tags"`
	DNSDomain          string                  `json:"dns_domain"`
	DNSName            string                  `json:"dns_name"`
	PortDetails        *floatingIPPortDetails  `json:"port_details"`
	PortForwardings    []exposedPortForwarding `json:"port_forwardings"`
	QoSPolicyID        *string                 `json:"qos_policy_id"`
	QoSNetworkPolicyID *string                 `json:"qos_network_policy_id"`
	standardAttributesBody
}

type floatingIPPortDetails struct {
	AdminStateUp bool   `json:"admin_state_up"`
	DeviceID     string `json:"device_id"`
	DeviceOwner  string `json:"device_owner"`
	MACAddress   string `json:"mac_address"`
	Name         string `json:"name"`
	NetworkID    string `json:"network_id"`
	Status       string `json:"status"`
}

type floatingIPResponse struct {
	FloatingIP floatingIPBody `json:"floatingip"`
}

func (h handler) describeFloatingIP(floatingIP domain.FloatingIP) floatingIPBody {
	optional := func(value string) *string {
		if value == "" {
			return nil
		}
		return &value
	}
	var fixedIP *string
	if floatingIP.FixedIP.IsValid() {
		fixedIP = optional(floatingIP.FixedIP.String())
	}
	return floatingIPBody{
		ID:                     floatingIP.ID,
		ProjectID:              floatingIP.ProjectID,
		TenantID:               floatingIP.ProjectID,
		Description:            floatingIP.Description,
		FloatingNetworkID:      floatingIP.FloatingNetworkID,
		FloatingIPAddress:      floatingIP.FloatingAddress.String(),
		RouterID:               optional(floatingIP.RouterID),
		PortID:                 optional(floatingIP.PortID),
		FixedIPAddress:         fixedIP,
		Status:                 floatingIP.Status,
		QoSPolicyID:            optional(floatingIP.QoSPolicyID),
		QoSNetworkPolicyID:     optional(h.service.NetworkQoSPolicyID(floatingIP.FloatingNetworkID)),
		Tags:                   describeTags(floatingIP.Tags),
		PortDetails:            h.floatingIPPortDetails(floatingIP),
		PortForwardings:        h.exposedPortForwardings(floatingIP.ID),
		standardAttributesBody: describeStandardAttributes(floatingIP.StandardAttributes),
	}
}

func (h handler) floatingIPPortDetails(floatingIP domain.FloatingIP) *floatingIPPortDetails {
	if floatingIP.PortID == "" {
		return nil
	}
	port, found := h.service.FloatingIPPort(floatingIP)
	if !found {
		return nil
	}
	return &floatingIPPortDetails{
		AdminStateUp: !port.AdminDown,
		DeviceID:     port.DeviceID,
		DeviceOwner:  port.DeviceOwner,
		MACAddress:   port.MACAddress,
		Name:         port.Name,
		NetworkID:    port.NetworkID,
		Status:       port.Status(),
	}
}

type floatingIPFields struct {
	networkID       *string
	subnetID        string
	floatingAddress netip.Addr
	routerID        *string
	description     *string
	portID          *string
	fixedIP         netip.Addr
	qosPolicyID     *string
	requestOwnership
}

func parseFloatingIPFields(data []byte, create bool) (floatingIPFields, error) {
	var parsed floatingIPFields
	if err := checkRequestAttributes(data, "floatingip", floatingIPAttributeSpecs, create); err != nil {
		return parsed, err
	}
	fields, err := readCreateFields(data, "floatingip")
	if err != nil {
		return parsed, errInvalidFloatingIPRequest
	}
	if !create && len(fields) == 0 {
		// An update that names nothing drops the association.
		// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L1476-L1490
		parsed.portID = new(string)
	}
	for field, value := range fields {
		null := bytes.Equal(value, []byte("null"))
		switch {
		case field == qosPolicyIDField:
			if parsed.qosPolicyID, err = parseQoSPolicyID(fields); err != nil {
				return parsed, err
			}
		case field == "port_id":
			portID := ""
			if !null && (!decodeCreateField(value, &portID) || !uuids.IsLike(portID)) {
				return parsed, errInvalidFloatingIPRequest
			}
			portID = strings.ToLower(portID)
			parsed.portID = &portID
		case field == "fixed_ip_address":
			if null {
				continue
			}
			var text string
			if !decodeCreateField(value, &text) {
				return parsed, errInvalidFloatingIPRequest
			}
			if parsed.fixedIP, err = netip.ParseAddr(text); err != nil || parsed.fixedIP.Zone() != "" {
				return parsed, errInvalidFloatingIPRequest
			}
		case field == "description":
			parsed.description, err = parseDescription(value)
			if err != nil {
				return parsed, err
			}
		case create && field == "floating_network_id":
			var networkID string
			if !decodeCreateField(value, &networkID) || !uuids.IsLike(networkID) {
				return parsed, errInvalidFloatingIPRequest
			}
			networkID = strings.ToLower(networkID)
			parsed.networkID = &networkID
		case create && field == "floating_ip_address":
			if null {
				continue
			}
			if parsed.floatingAddress, err = parseFloatingIPAddress(value); err != nil {
				return parsed, err
			}
		case create && field == "subnet_id":
			if null {
				continue
			}
			if !decodeCreateField(value, &parsed.subnetID) || !uuids.IsLike(parsed.subnetID) {
				return parsed, floatingIPFieldError{message: fmt.Sprintf(
					"Invalid input for subnet_id. Reason: '%s' is not a valid UUID.", pythonText(value))}
			}
			parsed.subnetID = strings.ToLower(parsed.subnetID)
		case field == "router_id":
			routerID := ""
			if !null && (!decodeCreateField(value, &routerID) || !uuids.IsLike(routerID)) {
				return parsed, floatingIPFieldError{message: fmt.Sprintf(
					"Invalid input for router_id. Reason: '%s' is not a valid UUID.", pythonText(value))}
			}
			routerID = strings.ToLower(routerID)
			parsed.routerID = &routerID
		case create && field == "project_id":
			if !decodeCreateField(value, &parsed.projectID) {
				return parsed, errInvalidFloatingIPRequest
			}
		case create && field == "tenant_id":
			if !decodeCreateField(value, &parsed.tenantID) {
				return parsed, errInvalidFloatingIPRequest
			}
		case create && (field == dnsNameField || field == dnsDomainField):
		default:
			return parsed, errInvalidFloatingIPRequest
		}
	}
	if create && parsed.networkID == nil {
		return parsed, errInvalidFloatingIPRequest
	}
	return parsed, nil
}

func parseFloatingIPAddress(value json.RawMessage) (netip.Addr, error) {
	address, reason := parseIPAddressValue(value)
	if reason != "" {
		return netip.Addr{}, floatingIPFieldError{message: "Invalid input for floating_ip_address. Reason: " + reason + "."}
	}
	return address, nil
}

type floatingIPCreatePlan struct {
	request app.FloatingIPCreate
	owner   string
}

func (h handler) createFloatingIP(w http.ResponseWriter, r *http.Request, projectID string) {
	caller := h.policyCaller(r)
	serveCreate(h, w, r, createSteps[floatingIPCreatePlan, domain.FloatingIP, floatingIPBody]{
		label:      "floating IP",
		resource:   "floatingip",
		collection: "floatingips",
		quota:      "floatingip",
		owner:      func(plan floatingIPCreatePlan) string { return plan.owner },
		plan: func(data []byte) (floatingIPCreatePlan, bool) {
			if caller.rejectForeignProject(w, data, "floatingip", projectID) {
				return floatingIPCreatePlan{}, false
			}
			fields, err := parseFloatingIPFields(data, true)
			if err != nil {
				writeFloatingIPRequestError(w, err)
				return floatingIPCreatePlan{}, false
			}
			owner, ok := caller.owner(projectID, fields.requestOwnership)
			if !ok {
				writeError(w, http.StatusBadRequest, "BadRequest", "Floating IP ownership must match the authenticated project.")
				return floatingIPCreatePlan{}, false
			}
			request := app.FloatingIPCreate{
				NetworkID: *fields.networkID, SubnetID: fields.subnetID, FixedIP: fields.fixedIP,
				FloatingAddress: fields.floatingAddress, Access: caller.floatingIPAccess(),
			}
			request.QoS = caller.qosAttachment(projectID, fields.qosPolicyID)
			if fields.routerID != nil {
				request.RouterID = *fields.routerID
			}
			if fields.description != nil {
				request.Description = *fields.description
			}
			if fields.portID != nil {
				request.PortID = *fields.portID
			}
			return floatingIPCreatePlan{request: request, owner: owner}, true
		},
		authorize: func(plan floatingIPCreatePlan) bool {
			var attributes []app.PolicyAttribute
			if plan.request.FloatingAddress.IsValid() {
				attributes = append(attributes, app.PolicyAttribute{Name: "floating_ip_address"})
			}
			if plan.request.QoS != nil && plan.request.QoS.PolicyID != "" {
				attributes = append(attributes, app.PolicyAttribute{Name: qosPolicyIDField})
			}
			target := policy.Target{"project_id": plan.owner, "tenant_id": plan.owner}
			return caller.authorizeCreate(w, "create_floatingip", attributes, target)
		},
		create: func(plan floatingIPCreatePlan) (domain.FloatingIP, error) {
			return h.service.CreateFloatingIP(plan.owner, plan.request)
		},
		fail: func(plan floatingIPCreatePlan, _ domain.FloatingIP, err error) {
			writeFloatingIPCreateError(w, plan.request, err)
		},
		describe: func(_ floatingIPCreatePlan, floatingIP domain.FloatingIP) floatingIPBody {
			return h.describeFloatingIP(floatingIP)
		},
	})
}

func (h handler) listFloatingIPs(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := webob.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The floating IP list query is malformed.")
		return
	}
	filter := app.FloatingIPListFilter{
		IDs:               query["id"],
		Descriptions:      query["description"],
		Revisions:         parseRevisionFilter(query),
		ProjectIDs:        query["project_id"],
		TenantIDs:         query["tenant_id"],
		NetworkIDs:        query["floating_network_id"],
		PortIDs:           query["port_id"],
		RouterIDs:         query["router_id"],
		Statuses:          query["status"],
		FixedAddresses:    query["fixed_ip_address"],
		FloatingAddresses: query["floating_ip_address"],
		Tags:              parseTagFilter(query),
	}
	if rejectInvalidFilters(w, r.URL.RawQuery, "id", "revision_number", "description", "project_id", "tenant_id", "floating_network_id",
		"port_id", "router_id", "status", "fixed_ip_address", "floating_ip_address", "tags", "tags-any", "not-tags", "not-tags-any") {
		return
	}
	options, ok := parseLegacyListOptions(w, query, floatingIPSortKeys...)
	if !ok {
		return
	}
	fields := requestedFields(query)
	caller := h.policyCaller(r)
	filter.AllProjects = caller.global
	page, err := h.service.ListFloatingIPsPage(projectID, filter, app.FloatingIPPageOptions{
		PageOptions: options,
	})
	if err != nil {
		writeFloatingIPError(w, options.Marker, "", err)
		return
	}
	var shown []string
	response := struct {
		FloatingIPs []any      `json:"floatingips"`
		Links       []pageLink `json:"floatingips_links,omitempty"`
	}{
		FloatingIPs: make([]any, len(page.Items)),
	}
	response.FloatingIPs = response.FloatingIPs[:0]
	for _, floatingIP := range page.Items {
		target, _ := h.service.FloatingIPTarget(floatingIP.ID)
		if caller.allowed("get_floatingip", target) {
			shown = append(shown, floatingIP.ID)
			response.FloatingIPs = append(response.FloatingIPs, selectFields(h.describeFloatingIP(floatingIP), fields))
		}
	}
	response.Links = h.shownLinks(r, Path+"/floatingips", shown)
	writeJSON(w, http.StatusOK, response)
}

func (h handler) showFloatingIP(w http.ResponseWriter, r *http.Request, projectID string) {
	floatingIPID := pathParam(r, "floatingIPID")
	caller := h.policyCaller(r)
	target, found := h.service.FloatingIPTarget(floatingIPID)
	acting := caller.acting(projectID, target, found)
	if _, err := h.service.GetFloatingIP(acting, floatingIPID); err == nil &&
		!caller.authorizeShow(w, "get_floatingip", target) {
		return
	}
	floatingIP, err := h.service.GetFloatingIPDetail(acting, floatingIPID)
	if errors.Is(err, app.ErrFloatingIPDetailUnavailable) {
		writeError(w, http.StatusServiceUnavailable, "HTTPServiceUnavailable", "Floating IP details are temporarily unavailable.")
		return
	}
	if err != nil {
		writeFloatingIPError(w, floatingIPID, "", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		FloatingIP any `json:"floatingip"`
	}{FloatingIP: selectFields(h.describeFloatingIP(floatingIP), requestedFields(webob.Query(r.URL.RawQuery)))})
}

func (h handler) updateFloatingIP(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "floatingip")
	if !ok {
		return
	}
	fields, err := parseFloatingIPFields(data, false)
	if err != nil {
		writeFloatingIPRequestError(w, err)
		return
	}
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	floatingIPID := pathParam(r, "floatingIPID")
	var attributes []app.PolicyAttribute
	if fields.qosPolicyID != nil {
		attributes = append(attributes, app.PolicyAttribute{Name: qosPolicyIDField})
	}
	callerProject := projectID
	projectID, ok = h.authorizeFloatingIPChange(w, r, projectID, floatingIPID, "update_floatingip", attributes)
	if !ok {
		return
	}
	floatingIP, err := h.service.UpdateFloatingIP(projectID, floatingIPID, app.FloatingIPUpdate{
		Description: fields.description, PortID: fields.portID, FixedIP: fields.fixedIP,
		RouterID: fields.routerID,
		QoS:      h.policyCaller(r).qosAttachment(callerProject, fields.qosPolicyID),
		Access:   h.policyCaller(r).floatingIPAccess(),
	}, ifMatch)
	if err != nil {
		if fields.routerID != nil && writeFloatingIPRouterError(w, *fields.routerID, err) {
			return
		}
		portID := ""
		if fields.portID != nil {
			portID = *fields.portID
		}
		writeFloatingIPError(w, floatingIPID, portID, err)
		return
	}
	writeJSON(w, http.StatusOK, floatingIPResponse{FloatingIP: h.describeFloatingIP(floatingIP)})
}

func (h handler) deleteFloatingIP(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	floatingIPID := pathParam(r, "floatingIPID")
	projectID, ok = h.authorizeFloatingIPChange(w, r, projectID, floatingIPID, "delete_floatingip", nil)
	if !ok {
		return
	}
	if err := h.service.DeleteFloatingIP(projectID, floatingIPID, ifMatch); err != nil {
		writeFloatingIPError(w, floatingIPID, "", err)
		return
	}
	writeNoContent(w)
}

func (h handler) authorizeFloatingIPChange(
	w http.ResponseWriter, r *http.Request, projectID, floatingIPID, action string, attributes []app.PolicyAttribute,
) (string, bool) {
	caller := h.policyCaller(r)
	target, found := h.service.FloatingIPTarget(floatingIPID)
	acting := caller.acting(projectID, target, found)
	if _, err := h.service.GetFloatingIP(acting, floatingIPID); err != nil {
		writeFloatingIPError(w, floatingIPID, "", err)
		return "", false
	}
	if !caller.authorizeChange(w, action, "get_floatingip", attributes, target) {
		return "", false
	}
	return acting, true
}

func writeFloatingIPRequestError(w http.ResponseWriter, err error) {
	if writeDescriptionError(w, err) || writeRequestError(w, err) {
		return
	}
	var fieldErr floatingIPFieldError
	switch {
	case errors.As(err, &fieldErr):
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", fieldErr.message)
	default:
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
	}
}

func writeFloatingIPCreateError(w http.ResponseWriter, request app.FloatingIPCreate, err error) {
	if writeFloatingIPRouterError(w, request.RouterID, err) {
		return
	}
	switch {
	case errors.Is(err, app.ErrFloatingIPOverQuota):
		writeError(w, http.StatusConflict, "OverQuota", "Quota exceeded for resources: ['floatingip'].")
	case errors.Is(err, app.ErrPortIPAlreadyAllocated):
		writeError(w, http.StatusConflict, "IpAddressAlreadyAllocated", err.Error())
	case errors.Is(err, app.ErrSubnetNotFound):
		writeError(w, http.StatusNotFound, "SubnetNotFound",
			fmt.Sprintf("Subnet %s could not be found.", request.SubnetID))
	case errors.Is(err, app.ErrFloatingIPSubnetNotOnNetwork):
		writeError(w, http.StatusBadRequest, "InvalidInput", fmt.Sprintf(
			"Invalid input for operation: Failed to create port on network %s, "+
				"because fixed_ips included invalid subnet %s.", request.NetworkID, request.SubnetID))
	default:
		writeFloatingIPError(w, "", request.PortID, err)
	}
}

func writeFloatingIPRouterError(w http.ResponseWriter, routerID string, err error) bool {
	switch {
	case errors.Is(err, app.ErrRouterNotFound):
		writeError(w, http.StatusNotFound, "RouterNotFound",
			fmt.Sprintf("Router %s could not be found", routerID))
	case errors.Is(err, app.ErrFloatingIPRouterGatewayMismatch):
		writeError(w, http.StatusConflict, "Conflict", "An unknown exception occurred.")
	default:
		return false
	}
	return true
}

func writeFloatingIPError(w http.ResponseWriter, floatingIPID, portID string, err error) {
	if writeTrunkRefusal(w, err) || writeIPAMError(w, err) || writeQoSAttachmentError(w, err) {
		return
	}
	var missingNetwork *app.NetworkNotFoundError
	var multipleIPv4 *app.FloatingIPPortMultipleIPv4Error
	var foreignSubnet *app.FixedIPSubnetError
	var refused *app.FloatingIPRequestError
	switch {
	case errors.As(err, new(*app.FloatingIPDuplicateError)):
		writeError(w, http.StatusConflict, "NeutronDbObjectDuplicateEntry", err.Error())
	case errors.As(err, &refused):
		writeFloatingIPRefusal(w, refused)
	case errors.As(err, &foreignSubnet):
		writeError(w, http.StatusBadRequest, "InvalidInput", "Invalid input for operation: "+err.Error()+".")
	case errors.Is(err, app.ErrFloatingIPInUseByForwarding):
		writeError(w, http.StatusConflict, "FipInUseByPortForwarding",
			fmt.Sprintf("Floating IP %s in use by Port Forwarding resources.", floatingIPID))
	case errors.Is(err, app.ErrFloatingIPNotFound):
		writeError(w, http.StatusNotFound, "FloatingIPNotFound",
			fmt.Sprintf("Floating IP %s could not be found", floatingIPID))
	case errors.As(err, &missingNetwork):
		writeNetworkNotFound(w, missingNetwork.ID)
	case errors.Is(err, app.ErrPortNotFound):
		writePortError(w, portID, err)
	case errors.As(err, new(*app.ExternalAddressExhaustedError)):
		writeError(w, http.StatusBadRequest, "ExternalIpAddressExhausted", err.Error())
	case errors.As(err, &multipleIPv4):
		writeError(w, http.StatusBadRequest, "BadRequest", "Bad floatingip request: "+multipleIPv4.Error()+".")
	default:
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to process the floating IP request.")
	}
}

func writeFloatingIPRefusal(w http.ResponseWriter, err *app.FloatingIPRequestError) {
	switch err.Kind {
	case app.ErrExternalGatewayForFloatingIPNotFound:
		writeError(w, http.StatusNotFound, "ExternalGatewayForFloatingIPNotFound", err.Error())
	case app.ErrFloatingIPPortAlreadyAssociated:
		writeError(w, http.StatusConflict, "FloatingIPPortAlreadyAssociated", err.Error())
	default:
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
	}
}
