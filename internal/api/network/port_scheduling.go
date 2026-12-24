package network

import (
	"encoding/json"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const (
	numaAffinityPolicyField = "numa_affinity_policy"
	deviceProfileField      = "device_profile"
)

var numaAffinityPolicies = []string{"required", "preferred", "legacy", "socket"}

// ML2 always lists the extensions of the NUMA affinity policy and the device
// profile, and stores the values only with extension drivers that are not
// loaded by default, so they are checked and then dropped.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L220-L268
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/port_numa_affinity_policy_socket.py
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/port_device_profile.py
var portSchedulingAttributeSpecs = []attributeSpec{
	{name: numaAffinityPolicyField, post: true, put: true, check: checkNUMAAffinityPolicy},
	{name: deviceProfileField, post: true, check: checkDeviceProfile},
	{name: "resource_request"},
}

func checkNUMAAffinityPolicy(field string, value json.RawMessage) error {
	var policy string
	if isNull(value) || decodeCreateField(value, &policy) && slices.Contains(numaAffinityPolicies, policy) {
		return nil
	}
	return invalidAttribute(field, pythonText(value)+" is not in valid_values")
}

func checkDeviceProfile(field string, value json.RawMessage) error {
	if isNull(value) {
		return nil
	}
	return checkStringAttribute(field, value)
}

type resourceRequestBody struct {
	Groups      []resourceRequestGroupBody `json:"request_groups"`
	SameSubtree []string                   `json:"same_subtree"`
}

type resourceRequestGroupBody struct {
	ID        string         `json:"id"`
	Required  []string       `json:"required"`
	Resources map[string]int `json:"resources"`
}

// describeResourceRequest returns nil for a caller that may not read the
// attribute and JSON null for a port that requests nothing.
func (h handler) describeResourceRequest(caller policyCaller, port domain.Port) *json.RawMessage {
	target, _ := h.service.PortTarget(port.ID)
	if !caller.allowed("get_port:resource_request", target) {
		return nil
	}
	encoded := json.RawMessage("null")
	if groups := h.service.PortResourceRequest(port); len(groups) > 0 {
		var body resourceRequestBody
		for _, group := range groups {
			body.Groups = append(body.Groups, resourceRequestGroupBody(group))
			body.SameSubtree = append(body.SameSubtree, group.ID)
		}
		encoded, _ = json.Marshal(body)
	}
	return &encoded
}
