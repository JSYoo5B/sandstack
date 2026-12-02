package network

import (
	"fmt"
	"strconv"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

// The native port-value converter validates each query value before filtering.
// Protocol-specific relationships between bounds apply only during creation.
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L179-L185
func parseRulePortFilter(value string) (int, *neutronError) {
	converted, ok := integers.Parse(value)
	port, err := strconv.Atoi(converted)
	if !ok || err != nil || port < 0 || port > 65535 {
		return 0, &neutronError{
			Type:    "SecurityGroupInvalidPortValue",
			Message: fmt.Sprintf("Invalid value for port %s", value),
		}
	}
	return port, nil
}
