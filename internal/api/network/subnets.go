package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type subnetBody struct {
	ID              string           `json:"id"`
	Name            string           `json:"name"`
	Description     string           `json:"description"`
	NetworkID       string           `json:"network_id"`
	ProjectID       string           `json:"project_id"`
	TenantID        string           `json:"tenant_id"`
	CIDR            string           `json:"cidr"`
	GatewayIP       *string          `json:"gateway_ip"`
	IPVersion       int              `json:"ip_version"`
	EnableDHCP      bool             `json:"enable_dhcp"`
	AllocationPools []allocationPool `json:"allocation_pools"`
	DNSNameservers  []string         `json:"dns_nameservers"`
	HostRoutes      []hostRouteBody  `json:"host_routes"`
	Tags            []string         `json:"tags"`
	IPv6AddressMode *string          `json:"ipv6_address_mode"`
	IPv6RAMode      *string          `json:"ipv6_ra_mode"`
	External        bool             `json:"router:external"`
	ServiceTypes    []string         `json:"service_types"`
	PublishFixedIP  bool             `json:"dns_publish_fixed_ip"`
	SubnetPoolID    *string          `json:"subnetpool_id"`
	SegmentID       json.RawMessage  `json:"segment_id,omitempty"`
	standardAttributesBody
}

type hostRouteBody struct {
	Destination string `json:"destination"`
	NextHop     string `json:"nexthop"`
}

type allocationPool struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type subnetResponse struct {
	Subnet subnetBody `json:"subnet"`
}

func describeSubnet(subnet domain.Subnet) subnetBody {
	var gateway *string
	if subnet.Gateway.IsValid() {
		address := subnet.Gateway.String()
		gateway = &address
	}
	nameservers := make([]string, len(subnet.DNSNameservers))
	for i, address := range subnet.DNSNameservers {
		nameservers[i] = address.String()
	}
	hostRoutes := make([]hostRouteBody, len(subnet.HostRoutes))
	for i, route := range subnet.HostRoutes {
		hostRoutes[i] = hostRouteBody{Destination: route.Destination.String(), NextHop: route.NextHop.String()}
	}
	pools := make([]allocationPool, len(subnet.AllocationPools))
	for i, pool := range subnet.AllocationPools {
		pools[i] = allocationPool{Start: pool.Start.String(), End: pool.End.String()}
	}
	return subnetBody{
		SubnetPoolID:           optionalString(subnet.SubnetPoolID),
		ID:                     subnet.ID,
		Name:                   subnet.Name,
		Description:            subnet.Description,
		NetworkID:              subnet.NetworkID,
		ProjectID:              subnet.ProjectID,
		TenantID:               subnet.ProjectID,
		CIDR:                   subnet.CIDR.String(),
		GatewayIP:              gateway,
		IPVersion:              subnetIPVersion(subnet),
		IPv6AddressMode:        optionalString(subnet.IPv6AddressMode),
		IPv6RAMode:             optionalString(subnet.IPv6RAMode),
		EnableDHCP:             subnet.EnableDHCP,
		External:               subnet.External,
		ServiceTypes:           append([]string{}, subnet.ServiceTypes...),
		PublishFixedIP:         subnet.DNSPublishFixedIP,
		standardAttributesBody: describeStandardAttributes(subnet.StandardAttributes),
		AllocationPools:        pools,
		DNSNameservers:         nameservers,
		HostRoutes:             hostRoutes,
		Tags:                   describeTags(subnet.Tags),
	}
}

func subnetIPVersion(subnet domain.Subnet) int {
	if subnet.CIDR.Addr().Is4() {
		return 4
	}
	return 6
}

func (h handler) createSubnet(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "subnet")
	if !ok {
		return
	}
	if bodies, bulk, fault := splitBulkCreate(data, "subnets", "subnet"); bulk {
		if fault != nil {
			writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
			return
		}
		h.createSubnets(w, r, projectID, bodies)
		return
	}
	plan, ok := h.planSubnetCreate(w, r, projectID, data)
	if !ok || !h.authorizeSubnetCreate(w, r, plan) {
		return
	}
	subnet, err := h.service.CreateSubnet(plan.owner, plan.params.networkID, plan.options)
	if err != nil {
		writeSubnetCreateError(w, plan.params.networkID, err)
		return
	}
	writeJSON(w, http.StatusCreated, subnetResponse{Subnet: h.presentSubnet(r, subnet)})
}

type subnetCreatePlan struct {
	params        createSubnetParams
	owner         string
	options       app.SubnetCreate
	target        policy.Target
	parentVisible bool
}

func parseSubnetCIDR(value string) (netip.Prefix, error) {
	address, err := netip.ParseAddr(value)
	if err == nil && address.Zone() == "" {
		return netip.PrefixFrom(address, address.BitLen()), nil
	}
	return netip.ParsePrefix(value)
}

func (h handler) planSubnetCreate(
	w http.ResponseWriter, r *http.Request, projectID string, data []byte,
) (subnetCreatePlan, bool) {
	if !h.checkCoreRequest(w, r, projectID, data, "subnet", subnetAttributeSpecs, true) {
		return subnetCreatePlan{}, false
	}
	params, err := parseCreateSubnet(data)
	if err != nil {
		writeSubnetRequestError(w, err)
		return subnetCreatePlan{}, false
	}
	caller := h.policyCaller(r)
	owner, ok := caller.owner(projectID, params.requestOwnership)
	if !ok {
		writeError(w, http.StatusBadRequest, "BadRequest", "Subnet ownership must match the authenticated project.")
		return subnetCreatePlan{}, false
	}
	if params.ipVersion != 4 && params.ipVersion != 6 {
		writeResourceRequestError(w, invalidAttribute("ip_version",
			fmt.Sprintf("%d is not in valid_values", params.ipVersion)))
		return subnetCreatePlan{}, false
	}
	var prefix netip.Prefix
	if params.cidr != "" {
		prefix, err = parseSubnetCIDR(params.cidr)
		if err != nil {
			writeError(w, http.StatusBadRequest, "InvalidInput",
				fmt.Sprintf("Invalid input for operation: %s is not in a CIDR format.", params.cidr))
			return subnetCreatePlan{}, false
		}
	}

	target, found := h.service.NetworkParentTarget(owner, params.networkID)
	return subnetCreatePlan{
		params: params, owner: owner, target: target,
		parentVisible: found && (caller.global || target["network:project_id"] == owner ||
			target[app.NetworkSharedField] == true),
		options: app.SubnetCreate{
			Name:            params.name,
			Description:     params.description,
			CIDR:            prefix,
			EnableDHCP:      params.enableDHCP,
			Gateway:         params.gateway,
			DNSNameservers:  params.dnsNameservers,
			HostRoutes:      params.hostRoutes,
			AllocationPools: params.allocationPools,

			IPVersion:            params.ipVersion,
			IPv6AddressMode:      params.ipv6AddressMode,
			IPv6RAMode:           params.ipv6RAMode,
			SubnetPoolID:         params.subnetPoolID,
			UseDefaultSubnetPool: params.useDefaultPool,
			PrefixLen:            params.prefixLen,
			Caller:               caller.appCaller(),
			ServiceTypes:         params.serviceTypes,
			DNSPublishFixedIP:    params.publishFixedIP,
			SegmentID:            params.segmentID,
		},
	}, true
}

func (h handler) authorizeSubnetCreate(w http.ResponseWriter, r *http.Request, plan subnetCreatePlan) bool {
	caller := h.policyCaller(r)
	if !caller.seesNetworkProjects() && h.service.ForeignUnsharedNetwork(plan.owner, plan.params.networkID) {
		writeResourceNotFound(w)
		return false
	}
	return !plan.parentVisible || !h.service.WithinQuota("subnet", plan.owner, 1) ||

		caller.authorizeCreate(w, "create_subnet",
			withSegmentAttribute(serviceTypeAttributes(plan.params.serviceTypes), plan.params.segmentSet), plan.target)
}

func writeSubnetCreateError(w http.ResponseWriter, networkID string, err error) {
	if errors.Is(err, app.ErrSubnetOverQuota) {
		writeError(w, http.StatusConflict, "OverQuota", "Quota exceeded for resources: ['subnet'].")
	} else if errors.Is(err, app.ErrNetworkNotFound) {
		writeNetworkNotFound(w, networkID)
	} else {
		writeSubnetError(w, "", err)
	}
}

func (h handler) listSubnets(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "the subnet list query is malformed")
		return
	}
	if rejectInvalidFilters(w, r.URL.RawQuery, subnetFilters...) {
		return
	}
	filter, err := parseSubnetListQuery(query)
	if err != nil {
		kind := "BadRequest"
		var versionErr subnetIPVersionFilterError
		if errors.Is(err, errSubnetListCIDR) || errors.As(err, new(booleanFilterError)) || errors.As(err, &versionErr) {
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
	options.Sort, err = parseSort(query, subnetSortKeys...)
	if err != nil {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", err.Error())
		return
	}
	fields := requestedFields(query)
	caller := h.policyCaller(r)
	filter.AllProjects = caller.global
	page, err := h.service.GetSubnetListPage(projectID, filter, app.SubnetPageOptions{
		PageOptions: options,
	})
	if err != nil {
		if errors.Is(err, app.ErrSubnetListUnavailable) {
			writeError(w, http.StatusServiceUnavailable, "ServiceUnavailable", "The service is unavailable.")
		} else {
			writeSubnetError(w, "", err)
		}
		return
	}
	var shown []string
	response := struct {
		Subnets []any      `json:"subnets"`
		Links   []pageLink `json:"subnets_links,omitempty"`
	}{
		Subnets: make([]any, len(page.Items)),
	}
	response.Subnets = response.Subnets[:0]
	for _, subnet := range page.Items {
		target, _ := h.service.SubnetTarget(projectID, subnet.ID)
		if caller.allowed("get_subnet", target) {
			shown = append(shown, subnet.ID)
			response.Subnets = append(response.Subnets, selectFields(h.presentSubnet(r, subnet), fields))
		}
	}
	response.Links = h.shownLinks(r, Path+"/subnets", shown)
	writeJSON(w, http.StatusOK, response)
}

func (h handler) showSubnet(w http.ResponseWriter, r *http.Request, projectID string) {
	subnetID := pathParam(r, "subnetID")
	caller := h.policyCaller(r)
	target, found := h.service.SubnetTarget(projectID, subnetID)
	subnet, err := h.service.GetSubnet(caller.acting(projectID, target, found), subnetID)
	if err != nil {
		writeSubnetError(w, subnetID, err)
		return
	}
	if !caller.authorizeShow(w, "get_subnet", target) {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Subnet any `json:"subnet"`
	}{Subnet: selectFields(h.presentSubnet(r, subnet), requestedFields(r.URL.Query()))})
}

func (h handler) updateSubnet(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "subnet")
	if !ok {
		return
	}
	if !h.checkCoreRequest(w, r, projectID, data, "subnet", subnetAttributeSpecs, false) {
		return
	}
	changes, err := parseUpdateSubnet(data)
	if err != nil {
		writeSubnetRequestError(w, err)
		return
	}
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	subnetID := pathParam(r, "subnetID")
	acting, ok := h.authorizeSubnetChange(w, r, projectID, subnetID, "update_subnet",
		withSegmentAttribute(serviceTypeAttributes(changes.ServiceTypes), changes.SegmentID != nil))
	if !ok {
		return
	}
	subnet, err := h.service.UpdateSubnet(acting, subnetID, changes, ifMatch)
	if err != nil {
		writeSubnetError(w, subnetID, err)
		return
	}
	writeJSON(w, http.StatusOK, subnetResponse{Subnet: h.presentSubnet(r, subnet)})
}

func writeSubnetRequestError(w http.ResponseWriter, err error) {
	if writeDescriptionError(w, err) || writeRequestError(w, err) {
		return
	}
	switch {
	case errors.Is(err, errInvalidNameservers), errors.Is(err, errInvalidHostRoutes),
		errors.Is(err, errInvalidSubnetPoolRequest):
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", err.Error())
	case errors.Is(err, app.ErrSubnetGateway):
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
	default:
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
	}
}

func (h handler) deleteSubnet(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	subnetID := pathParam(r, "subnetID")
	acting, ok := h.authorizeSubnetChange(w, r, projectID, subnetID, "delete_subnet", nil)
	if !ok {
		return
	}
	if err := h.service.DeleteSubnet(acting, subnetID, ifMatch); err != nil {
		writeSubnetError(w, subnetID, err)
		return
	}
	writeNoContent(w)
}

func (h handler) authorizeSubnetChange(
	w http.ResponseWriter, r *http.Request, projectID, subnetID, action string,
	attributes []app.PolicyAttribute,
) (string, bool) {
	caller := h.policyCaller(r)
	target, found := h.service.SubnetTarget(projectID, subnetID)
	acting := caller.acting(projectID, target, found)
	if _, err := h.service.GetSubnet(acting, subnetID); err != nil {
		writeSubnetError(w, subnetID, err)
		return "", false
	}
	if !caller.authorizeChange(w, action, "get_subnet", attributes, target) {
		return "", false
	}
	return acting, true
}

func writeSubnetError(w http.ResponseWriter, subnetID string, err error) {
	var overlap *app.SubnetOverlapError
	var gateway *app.SubnetGatewayError
	var gatewayIPAM *app.SubnetGatewayIPAMError
	var input *app.SubnetInputError
	var limit *app.SubnetLimitError
	var pool *app.AllocationPoolError
	var attached *app.SubnetGatewayAttachedError
	if writeSubnetAllocationError(w, err) {
		return
	}
	if writeSubnetSegmentError(w, err) || writeMTUError(w, err) {
		return
	}
	switch {
	case errors.As(err, &input):
		writeError(w, http.StatusBadRequest, "InvalidInput", input.Error())
	case errors.As(err, &limit):
		writeError(w, http.StatusBadRequest, limit.Type, limit.Error())
	case errors.As(err, &pool):
		writeAllocationPoolError(w, pool)
	case errors.As(err, &attached):
		writeError(w, http.StatusConflict, "GatewayIpInUse", attached.Error())
	case errors.Is(err, app.ErrSubnetNotFound):
		writeError(w, http.StatusNotFound, "SubnetNotFound", fmt.Sprintf("Subnet %s could not be found.", subnetID))
	case errors.Is(err, app.ErrSubnetForbidden):
		writeError(w, http.StatusForbidden, "PolicyNotAuthorized", "The subnet is owned by another project.")
	case errors.Is(err, app.ErrSubnetInUse):
		writeError(w, http.StatusConflict, "SubnetInUse", fmt.Sprintf(
			"Unable to complete operation on subnet %s: One or more ports have an IP allocation from this subnet.",
			subnetID))
	case errors.As(err, &overlap):
		writeError(w, http.StatusBadRequest, "InvalidInput", fmt.Sprintf(
			"Invalid input for operation: Requested subnet with cidr: %s for network: %s overlaps with another subnet.",
			overlap.CIDR, overlap.NetworkID))
	case errors.As(err, &gatewayIPAM):
		writeError(w, http.StatusConflict, "IpamValueInvalid", fmt.Sprintf(
			"Gateway IP %s cannot be the network or broadcast IP address %s", gatewayIPAM.Gateway, gatewayIPAM.CIDR))
	case errors.As(err, &gateway):
		writeError(w, http.StatusBadRequest, "InvalidInput", "Invalid input for operation: Gateway is not valid on subnet.")
	case errors.Is(err, app.ErrSubnetDHCPIncompatible):
		writeError(w, http.StatusBadRequest, "InvalidInput",
			"Invalid input for operation: Subnet has a prefix length that is incompatible with DHCP service enabled.")
	case errors.Is(err, app.ErrSubnetGatewayOverflow):
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
	case errors.Is(err, app.ErrSubnetCIDR), errors.Is(err, app.ErrSubnetGateway):
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to process the subnet request.")
	}
}

func writeSubnetAllocationError(w http.ResponseWriter, err error) bool {
	var request *app.SubnetRequestError
	var lookup *app.SubnetPoolLookupError
	var length *app.SubnetPrefixLengthError
	var allocation *app.SubnetAllocationError
	switch {
	case errors.As(err, &request):
		writeError(w, http.StatusBadRequest, "BadRequest", "Bad subnets request: "+request.Message+".")
	case errors.As(err, &lookup):
		writeError(w, http.StatusNotFound, "SubnetPoolNotFound",
			fmt.Sprintf("Subnet pool %s could not be found.", lookup.SubnetPoolID))
	case errors.As(err, &length) && length.Minimum:
		writeError(w, http.StatusBadRequest, "MinPrefixSubnetAllocationError", fmt.Sprintf(
			"Unable to allocate subnet with prefix length %d, minimum allowed prefix is %d.",
			length.PrefixLen, length.Bound))
	case errors.As(err, &length):
		writeError(w, http.StatusBadRequest, "MaxPrefixSubnetAllocationError", fmt.Sprintf(
			"Unable to allocate subnet with prefix length %d, maximum allowed prefix is %d.",
			length.PrefixLen, length.Bound))
	case errors.Is(err, app.ErrSubnetPoolQuotaExceeded):
		writeError(w, http.StatusConflict, "SubnetPoolQuotaExceeded", "Per-project subnet pool prefix quota exceeded.")
	case errors.As(err, &allocation):
		writeError(w, http.StatusInternalServerError, "SubnetAllocationError", allocation.Error())
	case errors.Is(err, app.ErrNetworkSubnetPoolAffinity):
		writeError(w, http.StatusBadRequest, "NetworkSubnetPoolAffinityError",
			"Subnets hosted on the same network must be allocated from the same subnet pool.")
	case errors.Is(err, app.ErrNetworkAddressScopeAffinity):
		writeError(w, http.StatusBadRequest, "NetworkAddressScopeAffinityError",
			"Subnets of the same address family hosted on the same network must all participate in the same "+
				"address scope.")
	default:
		return false
	}
	return true
}

func writeAllocationPoolError(w http.ResponseWriter, err *app.AllocationPoolError) {
	switch err.Kind {
	case app.ErrSubnetAllocationPoolBounds:
		writeError(w, http.StatusBadRequest, "OutOfBoundsAllocationPool", err.Error())
	case app.ErrSubnetAllocationPoolOverlap:
		writeError(w, http.StatusConflict, "OverlappingAllocationPools", err.Error())
	case app.ErrSubnetAllocationPoolGateway:
		writeError(w, http.StatusConflict, "GatewayConflictWithAllocationPools", err.Error())
	default:
		writeError(w, http.StatusBadRequest, "InvalidAllocationPool", err.Error())
	}
}
