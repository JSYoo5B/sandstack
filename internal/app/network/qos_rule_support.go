package network

import (
	"cmp"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type QoSRuleUnsupportedError struct {
	RuleType  string
	PortID    string
	NetworkID string
}

func (e *QoSRuleUnsupportedError) Error() string { return "the QoS rule is not supported" }

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/drivers/ovn/driver.py
func driverSupportsQoSRule(ruleType string) bool {
	return ruleType != domain.QoSRuleMinimumPacketRate && ruleType != domain.QoSRulePacketRateLimit
}

// checkQoSPortSupport looks at the VNIC type only while the port is not bound.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/drivers/manager.py#L137-L155
func checkQoSPortSupport(policy domain.QoSPolicy, port domain.Port) error {
	reachable := port.Binding.VNIC() == domain.VNICTypeNormal || port.Binding.VIFType() == domain.VIFTypeOVS
	for _, rule := range policy.Rules {
		if !reachable || !driverSupportsQoSRule(rule.Type) {
			return &QoSRuleUnsupportedError{RuleType: rule.Type, PortID: port.ID}
		}
	}
	return nil
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/drivers/manager.py#L157-L164
func checkQoSNetworkSupport(policy domain.QoSPolicy, networkID string) error {
	for _, rule := range policy.Rules {
		if !driverSupportsQoSRule(rule.Type) {
			return &QoSRuleUnsupportedError{RuleType: rule.Type, NetworkID: networkID}
		}
	}
	return nil
}

func (s *Service) checkQoSPorts(policy domain.QoSPolicy, member func(domain.Port) bool) error {
	var refused error
	first := ""
	for id, port := range s.ports {
		if !member(port) || (first != "" && id > first) {
			continue
		}
		if err := checkQoSPortSupport(policy, port); err != nil {
			first, refused = id, err
		}
	}
	return refused
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/qos_plugin.py#L622-L635
func (s *Service) checkQoSPolicyPorts(policy domain.QoSPolicy) error {
	return s.checkQoSPorts(policy, func(port domain.Port) bool {
		return cmp.Or(port.QoSPolicyID, s.networks[port.NetworkID].QoSPolicyID) == policy.ID
	})
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/qos_plugin.py#L527-L552
func (s *Service) checkQoSNetworkChange(networkID, current, requested string) error {
	if requested == "" || requested == current {
		return nil
	}
	policy := s.qosPolicies[requested]
	if err := checkQoSNetworkSupport(policy, networkID); err != nil {
		return err
	}
	return s.checkQoSPorts(policy, func(port domain.Port) bool {
		return port.NetworkID == networkID && port.QoSPolicyID == ""
	})
}
