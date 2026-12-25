package network

import (
	"encoding/json"
	"errors"
	"net/netip"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

var errInvalidSubnetRequest = errors.New("expected one subnet object with valid fields")
var errInvalidSubnetName = errors.New("subnet name must be printable and contain at most 255 characters")
var errInvalidNameservers = errors.New("expected a list of unique DNS nameserver IP addresses")

type createSubnetParams struct {
	networkID       string
	name            string
	description     string
	cidr            string
	ipVersion       int
	enableDHCP      bool
	gateway         *netip.Addr
	dnsNameservers  []netip.Addr
	hostRoutes      []domain.SubnetHostRoute
	allocationPools []domain.AllocationPool
	subnetPoolID    string
	prefixLen       *int
	useDefaultPool  bool
	serviceTypes    []string
	publishFixedIP  bool
	segmentID       string
	segmentSet      bool
	ipv6AddressMode string
	ipv6RAMode      string
	requestOwnership
}

func parseCreateSubnet(data []byte) (createSubnetParams, error) {
	fields, err := readCreateFields(data, "subnet")
	if err != nil {
		return createSubnetParams{}, errInvalidSubnetRequest
	}
	params := createSubnetParams{enableDHCP: true}
	for field, value := range fields {
		var target any
		switch field {
		case "network_id":
			target = &params.networkID
		case "name":
			target = &params.name
		case "description":
			description, err := parseDescription(value)
			if err != nil {
				return createSubnetParams{}, err
			}
			params.description = *description
			continue
		case "cidr":
			if string(value) == "null" {
				continue
			}
			target = &params.cidr
		case "subnetpool_id", "prefixlen", "use_default_subnetpool":
			if err := params.readSubnetPoolField(field, value); err != nil {
				return createSubnetParams{}, err
			}
			continue
		case "ip_version":
			params.ipVersion, _ = pythonInteger(value)
			continue
		case "ipv6_address_mode":
			if params.ipv6AddressMode, err = parseIPv6Mode(field, value); err != nil {
				return createSubnetParams{}, err
			}
			continue
		case "ipv6_ra_mode":
			if params.ipv6RAMode, err = parseIPv6Mode(field, value); err != nil {
				return createSubnetParams{}, err
			}
			continue
		case "enable_dhcp":
			enabled, err := parseBooleanAttribute(value)
			if err != nil {
				return createSubnetParams{}, err
			}
			params.enableDHCP = *enabled
			continue
		case "gateway_ip":
			params.gateway, err = parseSubnetGateway(value)
			if err != nil {
				return createSubnetParams{}, err
			}
			continue
		case "dns_nameservers":
			params.dnsNameservers, err = parseDNSNameservers(value)
			if err != nil {
				return createSubnetParams{}, err
			}
			continue
		case "host_routes":
			params.hostRoutes, err = parseSubnetHostRoutes(value)
			if err != nil {
				return createSubnetParams{}, err
			}
			continue
		case "allocation_pools":
			params.allocationPools, err = parseSubnetAllocationPools(value)
			if err != nil {
				return createSubnetParams{}, err
			}
			continue
		case serviceTypesField:
			params.serviceTypes, err = parseServiceTypes(value)
			if err != nil {
				return createSubnetParams{}, err
			}
			continue
		case segmentIDField:
			segmentID, err := parseSubnetSegmentID(value)
			if err != nil {
				return createSubnetParams{}, err
			}
			params.segmentID, params.segmentSet = *segmentID, *segmentID != ""
			continue
		case dnsPublishFixedIPField:
			publish, err := parseDNSPublishFixedIP(value)
			if err != nil {
				return createSubnetParams{}, err
			}
			params.publishFixedIP = *publish
			continue
		case "project_id":
			target = &params.projectID
		case "tenant_id":
			target = &params.tenantID
		default:
			return createSubnetParams{}, errInvalidSubnetRequest
		}
		if !decodeCreateField(value, target) {
			return createSubnetParams{}, errInvalidSubnetRequest
		}
	}
	if !uuids.IsLike(params.networkID) || fields["ip_version"] == nil {
		return createSubnetParams{}, errors.New("expected a network UUID and IP version")
	}
	if !validResourceName(params.name) {
		return createSubnetParams{}, errInvalidSubnetName
	}
	params.networkID = strings.ToLower(params.networkID)
	return params, nil
}

func parseIPv6Mode(field string, value json.RawMessage) (string, error) {
	var mode any
	if json.Unmarshal(value, &mode) != nil {
		return "", errInvalidSubnetRequest
	}
	switch mode {
	case nil:
		return "", nil
	case domain.IPv6ModeSLAAC, domain.IPv6ModeDHCPv6Stateful, domain.IPv6ModeDHCPv6Stateless:
		return mode.(string), nil
	}
	return "", invalidAttribute(field, pythonText(value)+" is not in valid_values")
}

func parseSubnetGateway(value json.RawMessage) (*netip.Addr, error) {
	var text *string
	if json.Unmarshal(value, &text) != nil {
		return nil, errInvalidSubnetRequest
	}
	var gateway netip.Addr
	if text == nil {
		return &gateway, nil
	}
	gateway, err := netip.ParseAddr(*text)
	if err != nil || gateway.Zone() != "" {
		return nil, app.ErrSubnetGateway
	}
	return &gateway, nil
}

func parseUpdateSubnet(data []byte) (app.SubnetUpdate, error) {
	fields, err := readCreateFields(data, "subnet")
	if err != nil {
		return app.SubnetUpdate{}, errInvalidSubnetRequest
	}
	var changes app.SubnetUpdate
	for field, value := range fields {
		var target any
		switch field {
		case "name":
			target = &changes.Name
		case "description":
			description, err := parseDescription(value)
			if err != nil {
				return app.SubnetUpdate{}, err
			}
			changes.Description = description
			continue
		case "enable_dhcp":
			changes.EnableDHCP, err = parseBooleanAttribute(value)
			if err != nil {
				return app.SubnetUpdate{}, err
			}
			continue
		case "gateway_ip":
			changes.Gateway, err = parseSubnetGateway(value)
			if err != nil {
				return app.SubnetUpdate{}, err
			}
			continue
		case "allocation_pools":
			changes.AllocationPools, err = parseSubnetAllocationPools(value)
			if err != nil {
				return app.SubnetUpdate{}, err
			}
			continue
		case "dns_nameservers":
			changes.DNSNameservers, err = parseDNSNameservers(value)
			if err != nil {
				return app.SubnetUpdate{}, err
			}
			continue
		case "host_routes":
			changes.HostRoutes, err = parseSubnetHostRoutes(value)
			if err != nil {
				return app.SubnetUpdate{}, err
			}
			continue
		case serviceTypesField:
			changes.ServiceTypes, err = parseServiceTypes(value)
			if err != nil {
				return app.SubnetUpdate{}, err
			}
			continue
		case segmentIDField:
			changes.SegmentID, err = parseSubnetSegmentID(value)
			if err != nil {
				return app.SubnetUpdate{}, err
			}
			continue
		case dnsPublishFixedIPField:
			changes.DNSPublishFixedIP, err = parseDNSPublishFixedIP(value)
			if err != nil {
				return app.SubnetUpdate{}, err
			}
			continue
		default:
			return app.SubnetUpdate{}, errInvalidSubnetRequest
		}
		if !decodeCreateField(value, target) {
			return app.SubnetUpdate{}, errInvalidSubnetRequest
		}
	}
	if changes.Name != nil && !validResourceName(*changes.Name) {
		return app.SubnetUpdate{}, errInvalidSubnetName
	}
	return changes, nil
}

func parseDNSNameservers(value json.RawMessage) ([]netip.Addr, error) {
	if isEmptyTextOrObject(value) {
		return []netip.Addr{}, nil
	}
	var nameservers []string
	if err := json.Unmarshal(value, &nameservers); err != nil {
		return nil, errInvalidNameservers
	}
	addresses := make([]netip.Addr, 0, len(nameservers))
	seen := make(map[netip.Addr]struct{}, len(nameservers))
	for _, address := range nameservers {
		ip, err := netip.ParseAddr(address)
		if err != nil || ip.Zone() != "" {
			return nil, errInvalidNameservers
		}
		if _, duplicate := seen[ip]; duplicate {
			return nil, errInvalidNameservers
		}
		seen[ip] = struct{}{}
		addresses = append(addresses, ip)
	}
	return addresses, nil
}

func (p *createSubnetParams) readSubnetPoolField(field string, value json.RawMessage) error {
	attributes := resourceAttributes{resource: "subnet", fields: map[string]json.RawMessage{field: value}}
	var requestErr *resourceRequestError
	switch field {
	case "subnetpool_id":
		if pythonText(value) == domain.PrefixDelegationPoolID {
			p.subnetPoolID = domain.PrefixDelegationPoolID
			return nil
		}
		var poolID *string
		requestErr = attributes.uuidOrNone(field, &poolID)
		if poolID != nil {
			p.subnetPoolID = *poolID
		}
	case "prefixlen":
		requestErr = attributes.integer(field, &p.prefixLen, true)
	default:
		var useDefault *bool
		requestErr = attributes.boolean(field, &useDefault)
		p.useDefaultPool = useDefault != nil && *useDefault
	}
	if requestErr != nil {
		return requestErr
	}
	return nil
}
