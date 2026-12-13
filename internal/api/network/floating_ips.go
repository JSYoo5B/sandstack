package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var errInvalidFloatingIPRequest = errors.New("expected one floatingip object with valid fields")

type floatingIPFieldError struct {
	message string
}

func (e floatingIPFieldError) Error() string {
	return e.message
}

type floatingIPBody struct {
	ID                string                 `json:"id"`
	ProjectID         string                 `json:"project_id"`
	TenantID          string                 `json:"tenant_id"`
	Description       string                 `json:"description"`
	FloatingNetworkID string                 `json:"floating_network_id"`
	FloatingIPAddress string                 `json:"floating_ip_address"`
	RouterID          *string                `json:"router_id"`
	PortID            *string                `json:"port_id"`
	FixedIPAddress    *string                `json:"fixed_ip_address"`
	Status            string                 `json:"status"`
	Tags              []string               `json:"tags"`
	DNSDomain         string                 `json:"dns_domain"`
	DNSName           string                 `json:"dns_name"`
	PortDetails       *floatingIPPortDetails `json:"port_details"`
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
		Tags:                   describeTags(floatingIP.Tags),
		PortDetails:            h.floatingIPPortDetails(floatingIP),
		standardAttributesBody: describeStandardAttributes(floatingIP.StandardAttributes),
	}
}

func (h handler) floatingIPPortDetails(floatingIP domain.FloatingIP) *floatingIPPortDetails {
	if floatingIP.PortID == "" {
		return nil
	}
	port, err := h.service.GetPort(floatingIP.ProjectID, floatingIP.PortID)
	if err != nil {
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
	requestOwnership
}

func parseFloatingIPFields(data []byte, create bool) (floatingIPFields, error) {
	var parsed floatingIPFields
	fields, err := readCreateFields(data, "floatingip")
	if err != nil {
		return parsed, errInvalidFloatingIPRequest
	}
	for field, value := range fields {
		null := bytes.Equal(value, []byte("null"))
		switch {
		case field == "port_id":
			portID := ""
			if !null && (!decodeCreateField(value, &portID) || !resourceUUIDPattern.MatchString(portID)) {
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
			if !decodeCreateField(value, &networkID) || !resourceUUIDPattern.MatchString(networkID) {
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
			if !decodeCreateField(value, &parsed.subnetID) || !resourceUUIDPattern.MatchString(parsed.subnetID) {
				return parsed, floatingIPFieldError{message: fmt.Sprintf(
					"Invalid input for subnet_id. Reason: '%s' is not a valid UUID.", pythonText(value))}
			}
			parsed.subnetID = strings.ToLower(parsed.subnetID)
		case field == "router_id":
			routerID := ""
			if !null && (!decodeCreateField(value, &routerID) || !resourceUUIDPattern.MatchString(routerID)) {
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
	invalid := func(reason string) error {
		return floatingIPFieldError{message: "Invalid input for floating_ip_address. Reason: " + reason + "."}
	}
	var text string
	if json.Unmarshal(value, &text) != nil {
		return netip.Addr{}, invalid(fmt.Sprintf("'%s' is not a valid IP address", pythonText(value)))
	}
	notValid := invalid(fmt.Sprintf("'%s' is not a valid IP address", text))
	if strings.ContainsFunc(text, unicode.IsSpace) {
		return netip.Addr{}, notValid
	}
	if !strings.Contains(text, ":") {
		octets := strings.Split(text, ".")
		if len(octets) != 4 {
			return netip.Addr{}, notValid
		}
		canonical := make([]string, len(octets))
		for i, octet := range octets {
			number, err := strconv.ParseUint(octet, 10, 8)
			if err != nil || octet == "" || octet[0] == '+' {
				return netip.Addr{}, notValid
			}
			canonical[i] = strconv.FormatUint(number, 10)
		}
		if recommended := strings.Join(canonical, "."); recommended != text {
			return netip.Addr{}, invalid(fmt.Sprintf(
				"'%s' is not an accepted IP address, '%s' is recommended", text, recommended))
		}
	}
	address, err := netip.ParseAddr(text)
	if err != nil || address.Zone() != "" {
		return netip.Addr{}, notValid
	}
	return address, nil
}

func (h handler) createFloatingIP(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "floatingip")
	if !ok {
		return
	}
	fields, err := parseFloatingIPFields(data, true)
	if err != nil {
		writeFloatingIPRequestError(w, err)
		return
	}
	caller := h.policyCaller(r)
	owner, ok := caller.owner(projectID, fields.requestOwnership)
	if !ok {
		writeError(w, http.StatusBadRequest, "BadRequest", "Floating IP ownership must match the authenticated project.")
		return
	}
	request := app.FloatingIPCreate{
		NetworkID: *fields.networkID, SubnetID: fields.subnetID, FixedIP: fields.fixedIP,
		FloatingAddress: fields.floatingAddress,
	}
	if fields.routerID != nil {
		request.RouterID = *fields.routerID
	}
	if fields.description != nil {
		request.Description = *fields.description
	}
	if fields.portID != nil {
		request.PortID = *fields.portID
	}
	var attributes []app.PolicyAttribute
	if fields.floatingAddress.IsValid() {
		attributes = append(attributes, app.PolicyAttribute{Name: "floating_ip_address"})
	}
	target := policy.Target{"project_id": owner, "tenant_id": owner}
	if h.service.WithinQuota("floatingip", owner, 1) &&
		!caller.authorizeCreate(w, "create_floatingip", attributes, target) {
		return
	}
	floatingIP, err := h.service.CreateFloatingIP(owner, request)
	if err != nil {
		writeFloatingIPCreateError(w, request, err)
		return
	}
	writeJSON(w, http.StatusCreated, floatingIPResponse{FloatingIP: h.describeFloatingIP(floatingIP)})
}

func (h handler) listFloatingIPs(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The floating IP list query is malformed.")
		return
	}
	filter := app.FloatingIPListFilter{
		IDs:               query["id"],
		Descriptions:      query["description"],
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
	for field := range query {
		switch field {
		case "id", "description", "project_id", "tenant_id", "floating_network_id", "port_id", "router_id",
			"status", "fixed_ip_address",
			"floating_ip_address", "limit", "marker", "page_reverse", "sort_key", "sort_dir", "tags", "tags-any", "not-tags", "not-tags-any":
		default:
			writeError(w, http.StatusBadRequest, "BadRequest",
				"The floating IP list query contains an unsupported parameter.")
			return
		}
	}
	options, err := parsePageOptions(query)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	order, err := parseFloatingIPListOrder(query)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	caller := h.policyCaller(r)
	filter.AllProjects = caller.global
	page, err := h.service.ListFloatingIPsPage(projectID, filter, app.FloatingIPPageOptions{
		PageOptions: options, Order: order,
	})
	if err != nil {
		writeFloatingIPError(w, options.Marker, "", err)
		return
	}
	response := struct {
		FloatingIPs []floatingIPBody `json:"floatingips"`
		Links       []pageLink       `json:"floatingips_links,omitempty"`
	}{
		FloatingIPs: make([]floatingIPBody, len(page.Items)),
		Links:       h.pageLinks(r, Path+"/floatingips", page.PageLinks),
	}
	response.FloatingIPs = response.FloatingIPs[:0]
	for _, floatingIP := range page.Items {
		target, _ := h.service.FloatingIPTarget(floatingIP.ID)
		if caller.allowed("get_floatingip", target) {
			response.FloatingIPs = append(response.FloatingIPs, h.describeFloatingIP(floatingIP))
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (h handler) showFloatingIP(w http.ResponseWriter, r *http.Request, projectID string) {
	floatingIPID := pathParam(r, "floatingIPID")
	caller := h.policyCaller(r)
	target, found := h.service.FloatingIPTarget(floatingIPID)
	floatingIP, err := h.service.GetFloatingIPDetail(caller.acting(projectID, target, found), floatingIPID)
	if errors.Is(err, app.ErrFloatingIPDetailUnavailable) {
		writeError(w, http.StatusServiceUnavailable, "HTTPServiceUnavailable", "Floating IP details are temporarily unavailable.")
		return
	}
	if err != nil {
		writeFloatingIPError(w, floatingIPID, "", err)
		return
	}
	if !caller.authorizeShow(w, "get_floatingip", target) {
		return
	}
	writeJSON(w, http.StatusOK, floatingIPResponse{FloatingIP: h.describeFloatingIP(floatingIP)})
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
	floatingIPID := pathParam(r, "floatingIPID")
	var attributes []app.PolicyAttribute
	if fields.routerID != nil {
		attributes = append(attributes, app.PolicyAttribute{Name: "router_id"})
	}
	projectID, ok = h.authorizeFloatingIPChange(w, r, projectID, floatingIPID, "update_floatingip", attributes)
	if !ok {
		return
	}
	floatingIP, err := h.service.UpdateFloatingIP(projectID, floatingIPID, app.FloatingIPUpdate{
		Description: fields.description, PortID: fields.portID, FixedIP: fields.fixedIP,
		RouterID: fields.routerID,
	})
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
	floatingIPID := pathParam(r, "floatingIPID")
	projectID, ok := h.authorizeFloatingIPChange(w, r, projectID, floatingIPID, "delete_floatingip", nil)
	if !ok {
		return
	}
	if err := h.service.DeleteFloatingIP(projectID, floatingIPID); err != nil {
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
	if writeDescriptionError(w, err) {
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
	if writeIPAMError(w, err) {
		return
	}
	var missingNetwork *app.NetworkNotFoundError
	switch {
	case errors.Is(err, app.ErrFloatingIPNotFound):
		writeError(w, http.StatusNotFound, "FloatingIPNotFound",
			fmt.Sprintf("Floating IP %s could not be found", floatingIPID))
	case errors.As(err, &missingNetwork):
		writeNetworkNotFound(w, missingNetwork.ID)
	case errors.Is(err, app.ErrPortNotFound):
		writePortError(w, portID, err)
	case errors.Is(err, app.ErrExternalGatewayForFloatingIPNotFound):
		writeError(w, http.StatusNotFound, "ExternalGatewayForFloatingIPNotFound", err.Error())
	case errors.Is(err, app.ErrFloatingIPPortAlreadyAssociated):
		writeError(w, http.StatusConflict, "FloatingIPPortAlreadyAssociated", err.Error())
	case errors.Is(err, app.ErrNetworkNotExternal), errors.Is(err, app.ErrFloatingIPNoIPv4Subnet),
		errors.Is(err, app.ErrFloatingIPFixedIPWithoutPort), errors.Is(err, app.ErrFloatingIPPortNoIPv4),
		errors.Is(err, app.ErrFloatingIPFixedIPNotOnPort):
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to process the floating IP request.")
	}
}
