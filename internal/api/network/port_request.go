package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

const maxDeviceFieldLength = 255

var errInvalidPortRequest = errors.New("expected one port object with valid fields")

type portFixedIPsError struct{ reason string }

func (e portFixedIPsError) Error() string {
	return "Invalid input for fixed_ips. Reason: " + e.reason + "."
}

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
	fixedIPs         *[]app.FixedIPRequest
	securityGroups   *[]string
	security         app.PortSecurity
	tags             []string
	extraDHCPOptions []app.ExtraDHCPOptionChange
	binding          domain.PortBinding
	deviceID         string
	deviceOwner      string
	admin            bool
	qosPolicyID      *string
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
		case "device_id", "device_owner":
			device, err := parsePortDevice(field, value)
			if err != nil {
				return createPortParams{}, err
			}
			if field == "device_id" {
				params.deviceID = *device
			} else {
				params.deviceOwner = *device
			}
			continue
		case "admin_state_up":
			enabled, err := parseBooleanAttribute(value)
			if err != nil {
				return createPortParams{}, err
			}
			params.adminStateUp = *enabled
			continue
		case "fixed_ips", "security_groups", "port_security_enabled", "allowed_address_pairs", "tags", "extra_dhcp_opts",
			"mac_address", bindingHostField, bindingVNICField, bindingProfileField, qosPolicyIDField,
			dnsNameField, dnsDomainField, numaAffinityPolicyField, deviceProfileField:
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
	if !uuids.IsLike(params.networkID) {
		return createPortParams{}, errors.New("expected a network UUID")
	}
	if !validResourceName(params.name) {
		return createPortParams{}, errors.New("port name must be printable and contain at most 255 characters")
	}
	params.networkID = strings.ToLower(params.networkID)
	params.qosPolicyID, err = parseQoSPolicyID(fields)
	if err != nil {
		return createPortParams{}, err
	}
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
	params.fixedIPs, err = parsePortFixedIPs(fields["fixed_ips"])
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
	if params.deviceID == "" {
		delete(fields, "device_id")
	}
	if params.deviceOwner == "" {
		delete(fields, "device_owner")
	}
	if params.qosPolicyID != nil && *params.qosPolicyID == "" {
		delete(fields, qosPolicyIDField)
	}
	binding, err := parsePortBinding(fields)
	if err != nil {
		return createPortParams{}, err
	}
	params.binding = binding.binding()
	if params.binding.VNICType == domain.VNICTypeNormal {
		delete(fields, bindingVNICField)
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
	refuse := func(reason string) (*[]string, error) {
		return nil, invalidAttribute("security_groups", reason)
	}
	items, ok := jsonList(value)
	if !ok {
		return refuse(fmt.Sprintf("'%s' is not a list", pythonText(value)))
	}
	seen := make(map[string]bool, len(items))
	var duplicates []string
	for _, item := range items {
		key, text := pythonRepr(item), pythonText(item)
		if seen[key] && !slices.Contains(duplicates, text) {
			duplicates = append(duplicates, text)
		}
		seen[key] = true
	}
	if len(duplicates) > 0 {
		return refuse(fmt.Sprintf("Duplicate items in the list: '%s'", strings.Join(duplicates, ", ")))
	}
	for _, item := range items {
		var id string
		if !decodeCreateField(item, &id) || !uuids.IsLike(id) {
			return refuse(fmt.Sprintf("'%s' is not a valid UUID", pythonText(item)))
		}
		if id = strings.ToLower(id); !slices.Contains(groups, id) {
			groups = append(groups, id)
		}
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
		case qosPolicyIDField:
			id, err := parseQoSPolicyID(fields)
			if err != nil {
				return updatePortParams{}, err
			}
			changes.QoS = &app.QoSAttachment{PolicyID: *id}
			continue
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
		case bindingHostField, bindingVNICField, bindingProfileField, dnsNameField, dnsDomainField,
			numaAffinityPolicyField:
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
			enabled, err := parseBooleanAttribute(value)
			if err != nil {
				return updatePortParams{}, err
			}
			changes.AdminStateUp = enabled
			continue
		case "device_id", "device_owner":
			device, err := parsePortDevice(field, value)
			if err != nil {
				return updatePortParams{}, err
			}
			if field == "device_id" {
				changes.DeviceID = device
			} else {
				changes.DeviceOwner = device
			}
			continue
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
			fixedIPs, err := parsePortFixedIPs(value)
			if err != nil {
				return updatePortParams{}, err
			}
			changes.FixedIPs = fixedIPs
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
	binding, err := parsePortBinding(fields)
	if err != nil {
		return updatePortParams{}, err
	}
	changes.PortBindingUpdate = app.PortBindingUpdate{
		BindingHost: binding.host, VNICType: binding.vnic, BindingProfile: binding.profile,
	}
	params := updatePortParams{
		changes:          changes,
		policyAttributes: portPolicyAttributes(fields),
	}
	if changes.MACAddress != nil {
		params.macPolicyRule = portMACUpdatePolicyRule(fields)
	}
	return params, nil
}

func parsePortFixedIPs(value json.RawMessage) (*[]app.FixedIPRequest, error) {
	if value == nil {
		return nil, nil
	}
	fixedIPs, err := parseFixedIPRequests(value, func(reason string) error { return portFixedIPsError{reason: reason} })
	if err != nil {
		return nil, err
	}
	return &fixedIPs, nil
}

type portDeviceError struct {
	attribute string
	reason    string
}

func (e portDeviceError) Error() string {
	return "Invalid input for " + e.attribute + ". Reason: " + e.reason + "."
}

func parsePortDevice(attribute string, raw json.RawMessage) (*string, error) {
	var value string
	if !decodeCreateField(raw, &value) {
		return nil, portDeviceError{attribute, fmt.Sprintf("'%s' is not a valid string", pythonText(raw))}
	}
	if utf8.RuneCountInString(value) > maxDeviceFieldLength {
		return nil, portDeviceError{attribute, fmt.Sprintf(
			"'%s' exceeds maximum length of %d", value, maxDeviceFieldLength)}
	}
	return &value, nil
}
