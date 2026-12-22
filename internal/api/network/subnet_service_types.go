package network

import (
	"encoding/json"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

const (
	serviceTypesField      = "service_types"
	dnsPublishFixedIPField = "dns_publish_fixed_ip"
)

var serviceTypePrefixes = []string{"network:", "neutron:", "baremetal:", "manila:", "compute:"}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/validators/__init__.py#L1492-L1520
func parseServiceTypes(raw json.RawMessage) ([]string, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, errInvalidSubnetRequest
	}
	types := []string{}
	switch value {
	case nil, false, "", float64(0):
		return types, nil
	}
	if object, ok := value.(map[string]any); ok && len(object) == 0 {
		return types, nil
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil, badResourceRequest("Subnet service types must be a list.")
	}
	for _, item := range items {
		var serviceType string
		if !decodeCreateField(item, &serviceType) {
			return nil, &resourceRequestError{
				kind:    "InvalidInputSubnetServiceType",
				message: "Subnet service type " + pythonText(item) + " is not a string.",
			}
		}
		if !hasServiceTypePrefix(serviceType) {
			return nil, &resourceRequestError{
				kind:    "InvalidSubnetServiceType",
				message: "Subnet service type " + serviceType + " does not correspond to a valid device owner.",
			}
		}
		for _, part := range strings.Split(serviceType, ",")[1:] {
			if hasServiceTypePrefix(strings.TrimSpace(part)) {
				return nil, invalidResourceInput("Subnet service type '%s' contains more than one service type. "+
					"Pass each service type as a separate list item.", serviceType)
			}
		}
		if !slices.Contains(types, serviceType) {
			types = append(types, serviceType)
		}
	}
	return types, nil
}

func hasServiceTypePrefix(value string) bool {
	return slices.ContainsFunc(serviceTypePrefixes, func(prefix string) bool {
		return strings.HasPrefix(value, prefix)
	})
}

func parseDNSPublishFixedIP(raw json.RawMessage) (*bool, error) {
	attributes := resourceAttributes{resource: "subnet", fields: map[string]json.RawMessage{dnsPublishFixedIPField: raw}}
	var publish *bool
	if err := attributes.boolean(dnsPublishFixedIPField, &publish); err != nil {
		return nil, err
	}
	return publish, nil
}

func serviceTypeAttributes(types []string) []app.PolicyAttribute {
	if types == nil {
		return nil
	}
	return []app.PolicyAttribute{{Name: serviceTypesField}}
}
