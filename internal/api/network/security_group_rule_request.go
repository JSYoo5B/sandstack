package network

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

var (
	securityGroupRuleCreateAttributes = []string{
		"security_group_id", "remote_group_id", "direction", "protocol", "port_range_min", "port_range_max",
		"ethertype", "remote_ip_prefix", "remote_address_group_id", "description", "project_id", "tenant_id",
	}
	securityGroupRuleReadOnlyAttributes = []string{
		"id", "normalized_cidr", "belongs_to_default_sg", "revision_number", "created_at", "updated_at",
	}
	portRuleProtocols = []string{"dccp", "sctp", "tcp", "udp", "udplite"}
	ipv6RuleProtocols = []string{
		"ipv6-encap", "ipv6-frag", "ipv6-icmp", "icmpv6", "ipv6-nonxt", "ipv6-opts", "ipv6-route",
		"41", "44", "58", "59", "60", "43",
	}
)

type createSecurityGroupRuleParams struct {
	groupID string
	rule    domain.SecurityGroupRule
	minimum *int
	maximum *int
	requestOwnership
}

// https://github.com/openstack/neutron/blob/93b49a8f/neutron/extensions/securitygroup.py#L230-L285
func checkSecurityGroupRuleUpdate(data []byte) *neutronError {
	attributes, fault := readResourceAttributes(data, "security_group_rule",
		slices.Concat(securityGroupRuleCreateAttributes, securityGroupRuleReadOnlyAttributes))
	if fault != nil {
		return ruleRequestError(fault)
	}
	if fault := attributes.rejectReadOnly(
		"id", "security_group_id", "remote_group_id", "direction", "protocol", "port_range_min", "port_range_max",
		"ethertype", "remote_ip_prefix", "tenant_id", "remote_address_group_id", "normalized_cidr",
		"belongs_to_default_sg", "revision_number", "created_at", "updated_at",
	); fault != nil {
		return ruleRequestError(fault)
	}
	var description string
	if fault := attributes.string("description", &description, false, 255); fault != nil {
		return ruleRequestError(fault)
	}
	return nil
}

func parseCreateSecurityGroupRule(data []byte) (createSecurityGroupRuleParams, *neutronError) {
	var params createSecurityGroupRuleParams
	attributes, requestFault := readResourceAttributes(data, "security_group_rule",
		slices.Concat(securityGroupRuleCreateAttributes, securityGroupRuleReadOnlyAttributes))
	if requestFault != nil {
		return params, ruleRequestError(requestFault)
	}
	ownership, requestFault := attributes.ownership()
	if requestFault != nil {
		return params, ruleRequestError(requestFault)
	}
	params.requestOwnership = ownership
	for _, field := range securityGroupRuleReadOnlyAttributes {
		if attributes.has(field) {
			return params, ruleRequestError(badResourceRequest("Attribute '%s' not allowed in POST", field))
		}
	}
	if requestFault := attributes.require("security_group_id", "direction"); requestFault != nil {
		return params, ruleRequestError(requestFault)
	}
	if requestFault := attributes.string("security_group_id", &params.groupID, false, 36); requestFault != nil {
		return params, ruleRequestError(requestFault)
	}
	params.groupID = strings.ToLower(params.groupID)
	params.rule.RemoteGroupID = optionalRuleText(attributes.fields["remote_group_id"])
	direction := attributes.fields["direction"]
	if json.Unmarshal(direction, &params.rule.Direction) != nil ||
		(params.rule.Direction != "ingress" && params.rule.Direction != "egress") {
		return params, ruleRequestError(invalidAttribute("direction", pythonText(direction)+" is not in valid_values"))
	}
	protocol, fault := parseRuleProtocol(attributes.fields["protocol"])
	if fault != nil {
		return params, fault
	}
	minimum, fault := parseRulePort(attributes.fields["port_range_min"])
	if fault != nil {
		return params, fault
	}
	maximum, fault := parseRulePort(attributes.fields["port_range_max"])
	if fault != nil {
		return params, fault
	}
	params.rule.EtherType, fault = parseRuleEtherType(attributes.fields["ethertype"])
	if fault != nil {
		return params, fault
	}
	prefix, fault := parseRulePrefix(attributes.fields["remote_ip_prefix"])
	if fault != nil {
		return params, fault
	}
	if requestFault := ownership.checkValue(); requestFault != nil {
		return params, ruleRequestError(requestFault)
	}
	if value, found := attributes.fields["description"]; found {
		description, err := parseDescription(value)
		if err != nil {
			return params, &neutronError{Type: "HTTPBadRequest", Message: err.Error()}
		}
		params.rule.Description = *description
	}
	params.rule.RemoteAddressGroupID = optionalRuleText(attributes.fields["remote_address_group_id"])
	params.rule.RemoteIPPrefix = prefix
	params.rule.Protocol = canonicalRuleProtocol(protocol, params.rule.EtherType)
	params.minimum, params.maximum = minimum, maximum
	return params, nil
}

// check applies the rule checks Neutron leaves to the plugin, which run after
// the policy check.
func (p *createSecurityGroupRuleParams) check() *neutronError {
	return checkSecurityGroupRule(&p.rule, p.minimum, p.maximum)
}

func ruleRequestError(fault *resourceRequestError) *neutronError {
	return &neutronError{Type: fault.kind, Message: fault.message}
}

func ruleError(kind, format string, args ...any) *neutronError {
	return &neutronError{Type: kind, Message: fmt.Sprintf(format, args...)}
}

func optionalRuleText(value json.RawMessage) string {
	if value == nil || string(value) == "null" {
		return ""
	}
	return pythonText(value)
}

// https://github.com/openstack/neutron/blob/93b49a8f/neutron/db/securitygroups_db.py#L767-L890
func checkSecurityGroupRule(rule *domain.SecurityGroupRule, minimum, maximum *int) *neutronError {
	if minimum != nil && maximum != nil && *minimum == 1 && *maximum == 65535 {
		minimum, maximum = nil, nil
	}
	if minimum != nil || maximum != nil {
		if fault := checkRulePortRange(rule.Protocol, minimum, maximum); fault != nil {
			return fault
		}
	}
	rule.PortRangeMin, rule.PortRangeMax = minimum, maximum
	prefix := rule.RemoteIPPrefix
	if prefix.IsValid() && prefix.Addr().Is4() != (rule.EtherType == "IPv4") {
		return ruleError("SecurityGroupRuleParameterConflict",
			"Conflicting value ethertype %s for CIDR %s", rule.EtherType, prefix)
	}
	if rule.EtherType == "IPv4" && slices.Contains(ipv6RuleProtocols, rule.Protocol) {
		return ruleError("SecurityGroupEthertypeConflictWithProtocol",
			"Invalid ethertype %s for protocol %s.", rule.EtherType, rule.Protocol)
	}
	remotes := 0
	for _, set := range []bool{prefix.IsValid(), rule.RemoteGroupID != "", rule.RemoteAddressGroupID != ""} {
		if set {
			remotes++
		}
	}
	if remotes > 1 {
		return ruleError("SecurityGroupMultipleRemoteEntites",
			"Only one of remote_ip_prefix or remote_group_id or remote_address_group_id may be provided.")
	}
	return nil
}

func checkRulePortRange(protocol string, minimum, maximum *int) *neutronError {
	if protocol == "" {
		return ruleError("SecurityGroupProtocolRequiredWithPorts",
			"Must also specify protocol if port range is given.")
	}
	number, known := ruleProtocolNumber(protocol)
	switch {
	case known && slices.ContainsFunc(portRuleProtocols, func(name string) bool {
		return domain.IPProtocolNumbers[name] == number
	}):
		if (minimum != nil && *minimum == 0) || (maximum != nil && *maximum == 0) {
			return ruleError("SecurityGroupInvalidPortValue", "Invalid value for port 0")
		}
		if minimum == nil || maximum == nil || *minimum > *maximum {
			return ruleError("SecurityGroupInvalidPortRange",
				"For TCP/UDP protocols, port_range_min must be <= port_range_max")
		}
	case known && (number == domain.IPProtocolNumbers["icmp"] || number == domain.IPProtocolNumbers["ipv6-icmp"]):
		for _, endpoint := range []struct {
			value       *int
			field, name string
		}{{minimum, "type", "port_range_min"}, {maximum, "code", "port_range_max"}} {
			if endpoint.value != nil && *endpoint.value > 255 {
				return ruleError("SecurityGroupInvalidIcmpValue",
					"Invalid value for ICMP %s (%s) %d. It must be 0 to 255.",
					endpoint.field, endpoint.name, *endpoint.value)
			}
		}
		if minimum == nil {
			return ruleError("SecurityGroupMissingIcmpType",
				"ICMP code (port-range-max) %d is provided but ICMP type (port-range-min) is missing.", *maximum)
		}
	default:
		text := "None"
		if known {
			text = strconv.Itoa(number)
		}
		return ruleError("SecurityGroupInvalidProtocolForPort",
			"Ports cannot be specified for protocol %s. Ports are only supported for %s.",
			text, strings.ToUpper(strings.Join(portRuleProtocols, ", ")))
	}
	return nil
}

func ruleProtocolNumber(protocol string) (int, bool) {
	if number, found := domain.IPProtocolNumbers[protocol]; found {
		return number, true
	}
	converted, ok := integers.Parse(protocol)
	number, err := strconv.Atoi(converted)
	return number, ok && err == nil
}

func parseRuleProtocol(value json.RawMessage) (string, *neutronError) {
	if value == nil || string(value) == "null" {
		return "", nil
	}
	text := pythonText(value)
	if text == "any" {
		return "", nil
	}
	if number, ok := pythonInteger(value); ok && number >= 0 && number <= 255 {
		return text, nil
	}
	var name string
	if json.Unmarshal(value, &name) != nil {
		return "", ruleProtocolError(text)
	}
	return parseRuleProtocolFilter(name)
}

func parseRulePort(value json.RawMessage) (*int, *neutronError) {
	if value == nil || string(value) == "null" {
		return nil, nil
	}
	port, ok := pythonInteger(value)
	if !ok || port < 0 || port > 65535 {
		return nil, ruleError("SecurityGroupInvalidPortValue", "Invalid value for port %s", pythonText(value))
	}
	return &port, nil
}

func parseRuleEtherType(value json.RawMessage) (string, *neutronError) {
	if value == nil {
		return "IPv4", nil
	}
	var text string
	if json.Unmarshal(value, &text) == nil {
		if etherType := canonicalRuleEtherType(text); etherType != "" {
			return etherType, nil
		}
	}
	return "", ruleEtherTypeError(pythonText(value))
}

func parseRuleEtherTypeFilter(value string) (string, *neutronError) {
	if etherType := canonicalRuleEtherType(value); etherType != "" {
		return etherType, nil
	}
	return "", ruleEtherTypeError(value)
}

func ruleEtherTypeError(value string) *neutronError {
	return ruleError("SecurityGroupRuleInvalidEtherType",
		"Security group rule for ethertype '%s' not supported. Allowed values are ['IPv4', 'IPv6'].", value)
}

func canonicalRuleProtocol(protocol, etherType string) string {
	if etherType != "IPv6" {
		return protocol
	}
	switch protocol {
	case "icmp", "icmpv6":
		return "ipv6-icmp"
	case "1":
		return "58"
	default:
		return protocol
	}
}

func parseRulePrefix(value json.RawMessage) (netip.Prefix, *neutronError) {
	switch string(value) {
	case "", "null", `""`, "false", "0":
		return netip.Prefix{}, nil
	}
	text := pythonText(value)
	prefix, err := netip.ParsePrefix(text)
	if err != nil {
		if address, err := netip.ParseAddr(text); err == nil && address.Zone() == "" {
			prefix = netip.PrefixFrom(address, address.BitLen())
		}
	}
	if !prefix.IsValid() {
		return netip.Prefix{}, ruleError("InvalidCIDR", "Invalid CIDR %s given as IP prefix.", text)
	}
	return prefix, nil
}
