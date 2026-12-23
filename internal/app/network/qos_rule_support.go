package network

import (
	"cmp"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type QoSRuleUnsupportedError struct {
	RuleType string
	PortID   string
}

func (e *QoSRuleUnsupportedError) Error() string { return "the port does not support the QoS rule" }

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/drivers/manager.py#L137-L155
func checkQoSPortSupport(policy domain.QoSPolicy, port domain.Port) error {
	if len(policy.Rules) == 0 || port.Binding.VNIC() == domain.VNICTypeNormal {
		return nil
	}
	return &QoSRuleUnsupportedError{RuleType: policy.Rules[0].Type, PortID: port.ID}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/qos_plugin.py#L622-L635
func (s *Service) checkQoSPolicyPorts(policy domain.QoSPolicy) error {
	first := domain.Port{}
	for id, port := range s.ports {
		effective := cmp.Or(port.QoSPolicyID, s.networks[port.NetworkID].QoSPolicyID)
		if effective == policy.ID && port.Binding.VNIC() != domain.VNICTypeNormal &&
			(first.ID == "" || id < first.ID) {
			first = port
		}
	}
	if first.ID == "" {
		return nil
	}
	return checkQoSPortSupport(policy, first)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/qos_plugin.py#L527-L552
func (s *Service) checkQoSNetworkPorts(networkID, current, requested string) error {
	if requested == "" || requested == current {
		return nil
	}
	first := domain.Port{}
	for id, port := range s.ports {
		if port.NetworkID == networkID && port.QoSPolicyID == "" &&
			port.Binding.VNIC() != domain.VNICTypeNormal && (first.ID == "" || id < first.ID) {
			first = port
		}
	}
	if first.ID == "" {
		return nil
	}
	return checkQoSPortSupport(s.qosPolicies[requested], first)
}
