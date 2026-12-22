package network

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

// The order follows Neutron's supported-protocol tuple in its error response.
var ruleProtocolFilterNames = []string{
	"any", "ah", "dccp", "egp", "esp", "gre", "hopopt", "icmp", "igmp", "ip", "ipip",
	"ipv6-encap", "ipv6-frag", "ipv6-icmp", "icmpv6", "ipv6-nonxt", "ipv6-opts", "ipv6-route",
	"ospf", "pgm", "rsvp", "sctp", "tcp", "udp", "udplite", "vrrp",
}

// Query conversion does not apply creation-time protocol equivalence or IPv6
// aliases. Only the exact lowercase "any" converts to the null sentinel.
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L151-L167
func parseRuleProtocolFilter(value string) (string, *neutronError) {
	if value == "any" {
		return "", nil
	}
	if converted, ok := integers.Parse(value); ok {
		number, err := strconv.Atoi(converted)
		if err == nil && number >= 0 && number <= 255 {
			return value, nil
		}
		return "", ruleProtocolError(value)
	}
	// Accepted names are ASCII. Avoid Unicode casing folds that differ from
	// Python's lower() and could turn an unsupported name into an ASCII name.
	for i := range len(value) {
		if value[i] > 127 {
			return "", ruleProtocolError(value)
		}
	}
	name := strings.ToLower(value)
	if slices.Contains(ruleProtocolFilterNames, name) {
		return name, nil
	}
	return "", ruleProtocolError(value)
}

func ruleProtocolError(value string) *neutronError {
	return &neutronError{
		Type: "SecurityGroupRuleInvalidProtocol",
		Message: fmt.Sprintf(
			"Security group rule protocol %s not supported. Only protocol values "+
				"(None, '%s') and integer representations [0 to 255] are supported.",
			value, strings.Join(ruleProtocolFilterNames, "', '"),
		),
	}
}
