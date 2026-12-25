package network

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

type portBody struct {
	ID             string        `json:"id"`
	Name           string        `json:"name"`
	Description    string        `json:"description"`
	NetworkID      string        `json:"network_id"`
	ProjectID      string        `json:"project_id"`
	TenantID       string        `json:"tenant_id"`
	MACAddress     string        `json:"mac_address"`
	AdminStateUp   bool          `json:"admin_state_up"`
	Status         string        `json:"status"`
	DeviceID       string        `json:"device_id"`
	DeviceOwner    string        `json:"device_owner"`
	FixedIPs       []portFixedIP `json:"fixed_ips"`
	SecurityGroups []string      `json:"security_groups"`
	PortSecurity   bool          `json:"port_security_enabled"`
	AddressPairs   []addressPair `json:"allowed_address_pairs"`
	Tags           *[]string     `json:"tags,omitempty"`
	IPAllocation   string        `json:"ip_allocation"`
	portBindingBody
	ExtraDHCPOpts      []extraDHCPOptionBody `json:"extra_dhcp_opts"`
	TrunkDetails       *trunkDetailsBody     `json:"trunk_details,omitempty"`
	QoSPolicyID        *string               `json:"qos_policy_id"`
	QoSNetworkPolicyID *string               `json:"qos_network_policy_id"`
	ResourceRequest    *json.RawMessage      `json:"resource_request,omitempty"`
	standardAttributesBody
}

type addressPair struct {
	IPAddress  string `json:"ip_address"`
	MACAddress string `json:"mac_address"`
}

type extraDHCPOptionBody struct {
	Name      string `json:"opt_name"`
	Value     string `json:"opt_value"`
	IPVersion int    `json:"ip_version"`
}

type portFixedIP struct {
	SubnetID  string `json:"subnet_id"`
	IPAddress string `json:"ip_address"`
}

type portResponse struct {
	Port portBody `json:"port"`
}

func describePort(port domain.Port) portBody {
	fixedIPs := []portFixedIP{}
	for _, fixedIP := range port.FixedIPs() {
		fixedIPs = append(fixedIPs, portFixedIP{SubnetID: fixedIP.SubnetID, IPAddress: fixedIP.Address.String()})
	}
	securityGroups := port.SecurityGroups
	if securityGroups == nil {
		securityGroups = []string{}
	}
	addressPairs := make([]addressPair, len(port.AllowedAddressPairs))
	for i, pair := range port.AllowedAddressPairs {
		addressPairs[i] = addressPair{IPAddress: pair.IPAddress, MACAddress: pair.MACAddress}
	}
	dhcpOptions := make([]extraDHCPOptionBody, len(port.ExtraDHCPOptions))
	for i, option := range port.ExtraDHCPOptions {
		dhcpOptions[i] = extraDHCPOptionBody{
			Name: option.Name, Value: option.Value, IPVersion: option.IPVersion,
		}
	}
	return portBody{
		ID:                     port.ID,
		Name:                   port.Name,
		Description:            port.Description,
		NetworkID:              port.NetworkID,
		ProjectID:              port.ProjectID,
		TenantID:               port.ProjectID,
		MACAddress:             port.MACAddress,
		AdminStateUp:           !port.AdminDown,
		Status:                 port.Status(),
		DeviceID:               port.DeviceID,
		DeviceOwner:            port.DeviceOwner,
		FixedIPs:               fixedIPs,
		SecurityGroups:         securityGroups,
		PortSecurity:           !port.PortSecurityDisabled,
		AddressPairs:           addressPairs,
		ExtraDHCPOpts:          dhcpOptions,
		IPAllocation:           cmp.Or(port.IPAllocation, domain.IPAllocationImmediate),
		QoSPolicyID:            optionalString(port.QoSPolicyID),
		standardAttributesBody: describeStandardAttributes(port.StandardAttributes),
	}
}

func (h handler) createPort(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "port")
	if !ok {
		return
	}
	if bodies, bulk, fault := splitBulkCreate(data, "ports", "port"); bulk {
		if fault != nil {
			writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
			return
		}
		h.createPorts(w, r, projectID, bodies)
		return
	}
	plan, ok := h.planPortCreate(w, r, projectID, data)
	if !ok || !h.authorizePortCreate(w, r, plan) {
		return
	}
	port, err := h.service.CreatePortWithRequest(plan.owner, plan.params.networkID, plan.request())
	if err != nil {
		writePortCreateError(w, plan.params, err)
		return
	}
	writeJSON(w, http.StatusCreated, portResponse{Port: h.describePortFor(h.policyCaller(r), port)})
}

type portCreatePlan struct {
	params createPortParams
	owner  string
	qos    *app.QoSAttachment

	anyProject bool
}

func (p portCreatePlan) request() app.PortCreate {
	params := p.params
	return app.PortCreate{
		Name: params.name, Description: params.description, AdminDown: !params.adminStateUp,
		MACAddress:     params.macAddress,
		FixedIPs:       params.fixedIPs,
		SecurityGroups: params.securityGroups, Security: params.security, Tags: params.tags,
		Binding:          params.binding,
		ExtraDHCPOptions: params.extraDHCPOptions,
		DeviceID:         params.deviceID,
		DeviceOwner:      params.deviceOwner,
		Admin:            params.admin,
		AnyNetwork:       p.anyProject,
		QoS:              p.qos,
	}
}

func (h handler) planPortCreate(
	w http.ResponseWriter, r *http.Request, projectID string, data []byte,
) (portCreatePlan, bool) {
	if !h.checkCoreRequest(w, r, projectID, data, "port", portAttributeSpecs, true) {
		return portCreatePlan{}, false
	}
	params, err := parseCreatePort(data)
	if err != nil {
		writePortRequestError(w, err)
		return portCreatePlan{}, false
	}
	owner, ok := h.policyCaller(r).owner(projectID, params.requestOwnership)
	if !ok {
		writeError(w, http.StatusBadRequest, "BadRequest", "Port ownership must match the authenticated project.")
		return portCreatePlan{}, false
	}
	params.admin = app.IsAdmin(h.policyCaller(r).credentials)
	qos := h.policyCaller(r).qosAttachment(projectID, params.qosPolicyID)
	return portCreatePlan{params: params, owner: owner, qos: qos, anyProject: h.policyCaller(r).global}, true
}

func (h handler) authorizePortCreate(w http.ResponseWriter, r *http.Request, plan portCreatePlan) bool {
	caller := h.policyCaller(r)
	params := plan.params
	if !caller.global && h.service.ForeignUnsharedNetwork(plan.owner, params.networkID) {
		writeResourceNotFound(w)
		return false
	}
	target, found := h.service.NetworkParentTarget(plan.owner, params.networkID)
	if found && h.service.WithinQuota("port", plan.owner) &&
		(caller.global || target["network:project_id"] == plan.owner || target[app.NetworkSharedField] == true) {
		target["network_id"] = params.networkID
		return caller.authorizeCreate(w, "create_port", params.policyAttributes, target)
	}
	return true
}

func writePortCreateError(w http.ResponseWriter, params createPortParams, err error) {
	if writeSecurityGroupRuleQuotaError(w, err) {
		return
	}
	switch {
	case errors.Is(err, app.ErrPortOverQuota):
		writeError(w, http.StatusConflict, "OverQuota", "Quota exceeded for resources: ['port'].")
	case errors.Is(err, app.ErrPortMACAddressForbidden):
		writeError(w, http.StatusForbidden, "PolicyNotAuthorized",
			params.macPolicyRule)
	case errors.Is(err, app.ErrNetworkNotFound):
		writeNetworkNotFound(w, params.networkID)
	default:
		if !writePortFieldError(w, err) {
			writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to create the port.")
		}
	}
}

func writePortFieldError(w http.ResponseWriter, err error) bool {
	if writeQoSAttachmentError(w, err) {
		return true
	}
	var device *app.DeviceIDNotOwnedByProjectError
	if errors.As(err, &device) {
		writeError(w, http.StatusConflict, "DeviceIDNotOwnedByProject", fmt.Sprintf(
			"The following device_id %s is not owned by your project or matches another project router.",
			device.DeviceID))
		return true
	}
	var bound *app.PortBoundError
	if errors.As(err, &bound) {
		writeError(w, http.StatusConflict, "PortBound", bound.Error())
		return true
	}
	var boundVNIC *app.BoundPortVNICError
	if errors.As(err, &boundVNIC) {
		writeError(w, http.StatusConflict, "PortInUse", boundVNIC.Error())
		return true
	}
	var duplicateMAC *app.PortMACAddressInUseError
	var duplicatePair *app.DuplicateAddressPairError
	var missingGroup *app.SecurityGroupNotFoundError
	var duplicateOption *app.ExtraDHCPOptionDuplicateError
	var missingOption *app.ExtraDHCPOptionNotFoundError
	switch {
	case errors.As(err, &duplicateMAC):
		writeError(w, http.StatusConflict, "MacAddressInUse", fmt.Sprintf(
			"Unable to complete operation for network %s. The mac address %s is in use.",
			duplicateMAC.NetworkID, duplicateMAC.MACAddress))
	case errors.As(err, &missingOption):
		message := fmt.Sprintf("Object ExtraDhcpOpt(opt_name=%s, ip_version=%d) not found.",
			pythontext.Quote(missingOption.Name), missingOption.IPVersion)
		writeError(w, http.StatusNotFound, "ObjectNotFound", message)
	case errors.As(err, &duplicateOption):
		message := fmt.Sprintf(
			"Failed to create a duplicate ExtraDhcpOpt: for attribute(s) ['opt_name', 'ip_version'] with value(s) [%s, %d]",
			pythontext.Quote(duplicateOption.Name), duplicateOption.IPVersion,
		)
		writeError(w, http.StatusConflict, "NeutronDbObjectDuplicateEntry", message)
	case errors.As(err, &missingGroup):
		message := fmt.Sprintf("Security group %s does not exist", missingGroup.ID)
		writeError(w, http.StatusNotFound, "SecurityGroupNotFound", message)
	case errors.Is(err, app.ErrSecurityGroupConflict):
		writeError(w, http.StatusConflict, "SecurityGroupConflict", err.Error())
	case errors.Is(err, app.ErrPortSecurityRequired):
		writeError(w, http.StatusBadRequest, "PortSecurityAndIPRequiredForSecurityGroups", err.Error())
	case errors.Is(err, app.ErrPortHasSecurityGroup):
		writeError(w, http.StatusConflict, "PortSecurityPortHasSecurityGroup", err.Error())
	case errors.Is(err, app.ErrAddressPairRequiresPortSecurity):
		writeError(w, http.StatusConflict, "AddressPairAndPortSecurityRequired", err.Error())
	case errors.As(err, &duplicatePair):
		writeError(w, http.StatusBadRequest, "DuplicateAddressPairInRequest", duplicateAddressPairMessage(duplicatePair.Pair))
	default:
		return writePortAddressError(w, err)
	}
	return true
}

func writePortRequestError(w http.ResponseWriter, err error) {
	if writeRequestError(w, err) {
		return
	}
	var macInvalid portMACRequestError
	var macConversion portMACConversionError
	var tagsErr portTagsError
	var bindingErr portBindingError
	var fixedIPsErr portFixedIPsError
	var descriptionErr descriptionError
	var deviceErr portDeviceError
	var dhcpErr extraDHCPOptionsError
	var dhcpOverflow extraDHCPOptionsOverflowError
	if writeRequestError(w, err) {
		return
	}
	switch {
	case errors.As(err, &macConversion):
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
	case errors.As(err, &macInvalid):
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", macInvalid.Error())
	case errors.As(err, &dhcpOverflow):
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
	case errors.As(err, &dhcpErr):
		writeError(w, http.StatusBadRequest, "InvalidInput", dhcpErr.Error())
	case errors.As(err, &descriptionErr):
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", descriptionErr.Error())
	case errors.As(err, &bindingErr):
		writeError(w, http.StatusBadRequest, bindingErr.kind, bindingErr.message)
	case errors.As(err, &deviceErr):
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", deviceErr.Error())
	case errors.As(err, &tagsErr):
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", tagsErr.Error())
	case errors.As(err, &fixedIPsErr):
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", fixedIPsErr.Error())
	case errors.As(err, new(addressPairError)):
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", err.Error())
	case errors.Is(err, errAddressPairUnreadableIP):
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", err.Error())
	case errors.Is(err, errAddressPairsExhausted):
		writeError(w, http.StatusBadRequest, "AllowedAddressPairExhausted", err.Error())
	case errors.Is(err, errAddressPairMissingIP):
		writeError(w, http.StatusBadRequest, "AllowedAddressPairsMissingIP", err.Error())
	case errors.Is(err, errDuplicateAddressPair):
		writeError(w, http.StatusBadRequest, "DuplicateAddressPairInRequest", err.Error())
	default:
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
	}
}

func writePortAddressError(w http.ResponseWriter, err error) bool {
	if writeIPAMError(w, err) {
		return true
	}
	var missingSubnet *app.FixedIPSubnetNotFoundError
	var foreignSubnet *app.FixedIPSubnetError
	var unconnected *app.HostNotConnectedError
	var incompatible *app.HostNotCompatibleError
	switch {
	case errors.As(err, &unconnected):
		writeError(w, http.StatusConflict, "HostNotConnectedToAnySegment", err.Error())
	case errors.As(err, &incompatible):
		writeError(w, http.StatusConflict, "HostNotCompatibleWithFixedIps", err.Error())
	case errors.Is(err, app.ErrFixedIPsSegments):
		writeError(w, http.StatusBadRequest, "FixedIpsSubnetsNotOnSameSegment", err.Error())
	case errors.As(err, &missingSubnet):
		writeError(w, http.StatusNotFound, "SubnetNotFound",
			fmt.Sprintf("Subnet %s could not be found.", missingSubnet.SubnetID))
	case errors.As(err, &foreignSubnet), errors.Is(err, app.ErrFixedIPRequiresSubnets),
		errors.Is(err, app.ErrFixedIPSelector):
		writeError(w, http.StatusBadRequest, "InvalidInput", "Invalid input for operation: "+err.Error()+".")
	case errors.Is(err, app.ErrPortInvalidSubnet):
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
	case errors.Is(err, app.ErrPortIPAlreadyAllocated):
		writeError(w, http.StatusConflict, "IpAddressAlreadyAllocated", err.Error())
	case errors.As(err, new(app.PortFloatingFixedIPError)):
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
	default:
		return false
	}
	return true
}

func (h handler) listPorts(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := webob.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The port list query is malformed.")
		return
	}
	if rejectFilters(w, r.URL.RawQuery, portFilterConverters, portFilters...) {
		return
	}
	filter, err := parsePortListQuery(query)
	if err != nil {
		kind := "BadRequest"
		if errors.As(err, new(booleanFilterError)) || errors.As(err, new(fixedIPsFilterError)) {
			kind = "InvalidInput"
		}
		writeError(w, http.StatusBadRequest, kind, err.Error())
		return
	}

	options, err := parsePageOptions(query)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	options.Sort, err = parseSort(query, portSortKeys...)
	if err != nil {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", err.Error())
		return
	}
	fields := requestedFields(query)
	caller := h.policyCaller(r)
	filter.AllProjects = caller.global
	page, err := h.service.GetPortListPage(projectID, filter, app.PortPageOptions{PageOptions: options})
	if errors.Is(err, app.ErrPortListUnavailable) {
		writeError(w, http.StatusServiceUnavailable, "ServiceUnavailable", "The service is unavailable.")
		return
	}
	if err != nil {
		writePortError(w, options.Marker, err)
		return
	}
	var shown []string
	response := struct {
		Ports []any      `json:"ports"`
		Links []pageLink `json:"ports_links,omitempty"`
	}{
		Ports: make([]any, len(page.Items)),
	}
	response.Ports = response.Ports[:0]
	tagsShown := false
	for i, port := range page.Items {
		target, _ := h.service.PortTarget(port.ID)
		if i == 0 {
			tagsShown = caller.allowed(portTagsRule, target)
		}
		if caller.allowed("get_port", target) {
			shown = append(shown, port.ID)
			body := h.describePortFor(caller, port)
			body.Tags = describeShownTags(port.Tags, tagsShown)
			response.Ports = append(response.Ports, selectFields(body, fields))
		}
	}
	response.Links = h.shownLinks(r, Path+"/ports", shown)
	writeJSON(w, http.StatusOK, response)
}

func (h handler) showPort(w http.ResponseWriter, r *http.Request, projectID string) {
	portID := pathParam(r, "portID")
	caller := h.policyCaller(r)
	target, found := h.service.PortTarget(portID)
	port, err := h.service.GetPort(caller.actingOnNetworkResource(projectID, target, found), portID)
	if err != nil {
		writePortError(w, portID, err)
		return
	}
	if !caller.authorizeShow(w, "get_port", target) {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Port any `json:"port"`
	}{Port: selectFields(h.describePortFor(caller, port), requestedFields(webob.Query(r.URL.RawQuery)))})
}

func (h handler) updatePort(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "port")
	if !ok {
		return
	}
	if !h.checkCoreRequest(w, r, projectID, data, "port", portAttributeSpecs, false) {
		return
	}
	params, err := parseUpdatePort(data)
	if err != nil {
		writePortRequestError(w, err)
		return
	}
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	params.changes.IfMatch = ifMatch
	portID := pathParam(r, "portID")
	acting, ok := h.authorizePortChange(w, r, projectID, portID, "update_port", params.policyAttributes)
	if !ok {
		return
	}
	params.changes.Admin = app.IsAdmin(h.policyCaller(r).credentials)
	params.changes.AnyProject = h.policyCaller(r).global
	if !h.policyCaller(r).global {
		params.changes.FloatingIPProjectID = projectID
	}
	if !params.changes.AnyProject {
		params.changes.SubnetScope = projectID
	}
	var access app.PortMACUpdateAccess
	if params.changes.MACAddress != nil {
		context, err := h.tokenContext(r.Header.Get("X-Auth-Token"))
		if err != nil {
			writeUnauthorized(w)
			return
		}
		for _, role := range context.Roles {
			switch pythontext.Lower(role.Name) {
			case "manager":
				access.Manager = true
			case "admin":
				access.Admin = true
			case "service":
				access.Service = true
			}
		}
	}
	if params.changes.QoS != nil {
		params.changes.QoS = h.policyCaller(r).qosAttachment(projectID, &params.changes.QoS.PolicyID)
	}
	port, err := h.service.UpdatePortWithMACAccess(acting, portID, params.changes, access)
	if err != nil {
		if errors.Is(err, app.ErrPortUpdateUnavailable) {
			writeError(w, http.StatusServiceUnavailable, "ServiceUnavailable", "The service is unavailable.")
			return
		}
		if errors.Is(err, app.ErrPortMACUpdateForbidden) {
			writeError(w, http.StatusForbidden, "PolicyNotAuthorized", params.macPolicyRule)
			return
		}
		if errors.Is(err, app.ErrPortFixedIPUpdateWithoutKeys) {
			writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
				"Request Failed: internal server error while processing your request.")
			return
		}
		var unsupported *app.UnsupportedPortDeviceOwnerError
		if errors.As(err, &unsupported) {
			// The pinned ML2 implementation interpolates Python's builtin id.
			writeError(w, http.StatusConflict, "UnsupportedPortDeviceOwner", fmt.Sprintf(
				"Operation mac address update is not supported for device_owner %s on port <built-in function id>.",
				unsupported.DeviceOwner))
			return
		}
		if !writePortFieldError(w, err) {
			writePortError(w, portID, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Port any `json:"port"`
	}{Port: selectFields(h.describePortFor(h.policyCaller(r), port), requestedFields(webob.Query(r.URL.RawQuery)))})
}

func (h handler) deletePort(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	portID := pathParam(r, "portID")
	acting, ok := h.authorizePortChange(w, r, projectID, portID, "delete_port", nil)
	if !ok {
		return
	}
	floatingIPProjectID := projectID
	if h.policyCaller(r).global {
		floatingIPProjectID = ""
	}
	if err := h.service.DeletePortSeeingFloatingIPs(floatingIPProjectID, acting, portID, ifMatch); err != nil {
		writePortError(w, portID, err)
		return
	}
	writeNoContent(w)
}

func (h handler) authorizePortChange(
	w http.ResponseWriter, r *http.Request, projectID, portID, action string, attributes []app.PolicyAttribute,
) (string, bool) {
	caller := h.policyCaller(r)
	target, found := h.service.PortTarget(portID)
	acting := caller.actingOnNetworkResource(projectID, target, found)
	if _, err := h.service.GetPort(acting, portID); err != nil {
		writePortError(w, portID, err)
		return "", false
	}
	if !caller.authorizeChange(w, action, "get_port", attributes, target) {
		return "", false
	}
	return acting, true
}

func writePortError(w http.ResponseWriter, portID string, err error) {
	if writeTrunkRefusal(w, err) {
		return
	}
	if errors.Is(err, app.ErrPortBindingState) {
		writeInternalError(w)
		return
	}
	if errors.Is(err, app.ErrPortNotFound) {
		writeError(w, http.StatusNotFound, "PortNotFound", fmt.Sprintf("Port %s could not be found.", portID))
		return
	}
	if errors.Is(err, app.ErrPortFloatingIPAssociated) {
		writeError(w, http.StatusConflict, "FipAssociated", fmt.Sprintf(
			"Unable to complete the operation on port %s because the port still has an associated floating IP.", portID))
		return
	}
	var servicePort *app.ServicePortInUseError
	if errors.As(err, &servicePort) {
		writeError(w, http.StatusConflict, "ServicePortInUse", fmt.Sprintf(
			"Port %s cannot be deleted directly via the port API: has device owner %s.",
			servicePort.PortID, servicePort.DeviceOwner))
		return
	}
	if errors.Is(err, app.ErrGatewayPortReferenced) {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
		return
	}
	if errors.As(err, new(app.RouterPortWithoutAddressError)) {
		writeError(w, http.StatusConflict, "ServicePortInUse", err.Error())
		return
	}
	if errors.Is(err, app.ErrRouterNotFound) {
		writeError(w, http.StatusNotFound, "RouterNotFound", err.Error())
		return
	}
	if errors.Is(err, app.ErrServicePortInUse) {
		writeError(w, http.StatusConflict, "ServicePortInUse", "The port is managed by a router interface.")
		return
	}
	writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to process the port request.")
}
