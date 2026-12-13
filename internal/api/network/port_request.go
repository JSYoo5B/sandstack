package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

var errInvalidPortRequest = errors.New("expected one port object with valid fields")
var errInvalidFixedIPs = errors.New("fixed_ips must be empty or contain one subnet UUID, IPv4 address, or both")

type portTagsError struct {
	reason string
}

func (e portTagsError) Error() string {
	return fmt.Sprintf("Invalid input for tags. Reason: %s.", e.reason)
}

type createPortParams struct {
	networkID        string
	macAddress       *string
	macPolicyRule    string
	policyAttributes []app.PolicyAttribute
	name             string
	description      string
	adminStateUp     bool
	subnetID         *string
	fixedIP          netip.Addr
	securityGroups   *[]string
	security         app.PortSecurity
	tags             []string
	extraDHCPOptions []app.ExtraDHCPOptionChange
	requestOwnership
}

func parseCreatePort(data []byte) (createPortParams, error) {
	fields, err := readCreateFields(data, "port")
	if err != nil {
		return createPortParams{}, errInvalidPortRequest
	}
	params := createPortParams{adminStateUp: true}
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
				return createPortParams{}, err
			}
			params.description = *description
			continue
		case "admin_state_up":
			target = &params.adminStateUp
		case "fixed_ips", "security_groups", "port_security_enabled", "allowed_address_pairs", "tags", "extra_dhcp_opts",
			"mac_address":
			continue
		case "project_id":
			target = &params.projectID
		case "tenant_id":
			target = &params.tenantID
		default:
			return createPortParams{}, errInvalidPortRequest
		}
		if !decodeCreateField(value, target) {
			return createPortParams{}, errInvalidPortRequest
		}
	}
	if !resourceUUIDPattern.MatchString(params.networkID) {
		return createPortParams{}, errors.New("expected a network UUID")
	}
	if !validResourceName(params.name) {
		return createPortParams{}, errors.New("port name must be printable and contain at most 255 characters")
	}
	params.networkID = strings.ToLower(params.networkID)
	params.macAddress, err = parseCreatePortMAC(fields["mac_address"])
	if err != nil {
		return createPortParams{}, err
	}
	if value, ok := fields["tags"]; ok {
		params.tags, err = parseTagList(value)
		if err != nil {
			return createPortParams{}, portTagsError{reason: err.Error()}
		}
	}
	params.subnetID, params.fixedIP, err = parsePortFixedIP(fields["fixed_ips"])
	if err != nil {
		return createPortParams{}, err
	}
	params.securityGroups, err = parsePortSecurityGroups(fields["security_groups"])
	if err != nil {
		return createPortParams{}, err
	}
	params.security.Enabled, err = parsePortSecurityEnabled(fields["port_security_enabled"])
	if err != nil {
		return createPortParams{}, err
	}
	params.security.AllowedAddressPairs, err = parseAllowedAddressPairs(fields["allowed_address_pairs"])
	if err != nil {
		return createPortParams{}, err
	}
	params.extraDHCPOptions, err = parseExtraDHCPOptions(fields["extra_dhcp_opts"])
	if err != nil {
		return createPortParams{}, err
	}
	if params.macAddress != nil {
		params.macPolicyRule = portMACCreatePolicyRule(fields)
	}
	params.policyAttributes = portPolicyAttributes(fields)
	return params, nil
}

func parsePortSecurityGroups(value json.RawMessage) (*[]string, error) {
	if value == nil {
		return nil, nil
	}
	groups := []string{}
	if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		return &groups, nil
	}
	errInvalidGroups := errors.New("security_groups must be null or a list of unique security group UUIDs")
	if !decodeCreateField(value, &groups) {
		return nil, errInvalidGroups
	}
	seen := make(map[string]bool, len(groups))
	for i, id := range groups {
		id = strings.ToLower(id)
		if !resourceUUIDPattern.MatchString(id) || seen[id] {
			return nil, errInvalidGroups
		}
		seen[id] = true
		groups[i] = id
	}
	return &groups, nil
}

type updatePortParams struct {
	changes          app.PortUpdate
	macPolicyRule    string
	policyAttributes []app.PolicyAttribute
}

func parseUpdatePort(data []byte) (updatePortParams, error) {
	fields, err := readCreateFields(data, "port")
	if err != nil {
		return updatePortParams{}, errInvalidPortRequest
	}
	var changes app.PortUpdate
	for field, value := range fields {
		var target any
		switch field {
		case "mac_address":
			mac, err := parseCreatePortMAC(value)
			if err != nil {
				return updatePortParams{}, err
			}
			changes.MACAddress = mac
			continue
		case "extra_dhcp_opts":
			options, err := parseExtraDHCPOptions(value)
			if err != nil {
				return updatePortParams{}, err
			}
			changes.ExtraDHCPOptions = options
			continue
		case "name":
			target = &changes.Name
		case "description":
			description, err := parseDescription(value)
			if err != nil {
				return updatePortParams{}, err
			}
			changes.Description = description
			continue
		case "admin_state_up":
			target = &changes.AdminStateUp
		case "security_groups":
			groups, err := parsePortSecurityGroups(value)
			if err != nil {
				return updatePortParams{}, err
			}
			changes.SecurityGroups = groups
			continue
		case "port_security_enabled":
			enabled, err := parsePortSecurityEnabled(value)
			if err != nil {
				return updatePortParams{}, err
			}
			changes.PortSecurityEnabled = enabled
			continue
		case "allowed_address_pairs":
			pairs, err := parseAllowedAddressPairs(value)
			if err != nil {
				return updatePortParams{}, err
			}
			changes.AllowedAddressPairs = pairs
			continue
		case "fixed_ips":
			subnetID, address, err := parsePortFixedIP(value)
			if err != nil {
				return updatePortParams{}, err
			}
			if subnetID != nil && *subnetID == "" {
				subnetID = nil
			}
			changes.FixedIPs = &app.PortFixedIPUpdate{SubnetID: subnetID, Address: address}
			continue
		default:
			return updatePortParams{}, errInvalidPortRequest
		}
		if !decodeCreateField(value, target) {
			return updatePortParams{}, errInvalidPortRequest
		}
	}
	if changes.Name != nil && !validResourceName(*changes.Name) {
		return updatePortParams{}, errors.New("port name must be printable and contain at most 255 characters")
	}
	params := updatePortParams{changes: changes, policyAttributes: portPolicyAttributes(fields)}
	if changes.MACAddress != nil {
		params.macPolicyRule = portMACUpdatePolicyRule(fields)
	}
	return params, nil
}

func parsePortFixedIP(value json.RawMessage) (*string, netip.Addr, error) {
	if value == nil {
		return nil, netip.Addr{}, nil
	}
	var requested []json.RawMessage
	if !decodeCreateField(value, &requested) || len(requested) > 1 {
		return nil, netip.Addr{}, errInvalidFixedIPs
	}
	if len(requested) == 0 {
		noSubnet := ""
		return &noSubnet, netip.Addr{}, nil
	}
	fields, err := readUniqueObject(requested[0])
	if err != nil || len(fields) == 0 {
		return nil, netip.Addr{}, errInvalidFixedIPs
	}
	var subnetID *string
	var fixedIP netip.Addr
	for field, value := range fields {
		var text string
		if !decodeCreateField(value, &text) {
			return nil, netip.Addr{}, errInvalidFixedIPs
		}
		switch field {
		case "subnet_id":
			if !resourceUUIDPattern.MatchString(text) {
				return nil, netip.Addr{}, errInvalidFixedIPs
			}
			id := strings.ToLower(text)
			subnetID = &id
		case "ip_address":
			fixedIP, err = netip.ParseAddr(text)
			if err != nil || !fixedIP.Is4() {
				return nil, netip.Addr{}, errInvalidFixedIPs
			}
		default:
			return nil, netip.Addr{}, errInvalidFixedIPs
		}
	}
	return subnetID, fixedIP, nil
}
