package network

import (
	"cmp"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var traitSeparator = regexp.MustCompile(`[^0-9A-Za-z]+`)

// ResourceRequestGroup is one Placement request group of a port.
type ResourceRequestGroup struct {
	ID        string
	Required  []string
	Resources map[string]int
}

// PortResourceRequest lists the Placement resources that the minimum rates of
// the port's policy, or else of its network's policy, ask for.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/qos/qos_plugin.py#L125-L278
func (s *Service) PortResourceRequest(port domain.Port) []ResourceRequestGroup {
	s.mu.RLock()
	defer s.mu.RUnlock()

	network := s.networks[port.NetworkID]
	policy, found := s.qosPolicies[cmp.Or(port.QoSPolicyID, network.QoSPolicyID)]
	if !found {
		return nil
	}
	vnicTrait := customTrait("VNIC_TYPE_" + port.Binding.VNIC())
	networkTrait := "CUSTOM_NETWORK_TUNNEL_PROVIDER"
	if len(network.Segments) > 0 {
		if physicalNetwork := stringValue(network.Segments[0].PhysicalNetwork); physicalNetwork != "" {
			networkTrait = customTrait("PHYSNET_" + physicalNetwork)
		}
	}
	var groups []ResourceRequestGroup
	bandwidth := minimumRateGroup(port.ID, policy, domain.QoSRuleMinimumBandwidth, map[string]string{
		domain.QoSDirectionIngress: "NET_BW_IGR_KILOBIT_PER_SEC",
		domain.QoSDirectionEgress:  "NET_BW_EGR_KILOBIT_PER_SEC",
	})
	if len(bandwidth.Resources) > 0 {
		bandwidth.Required = []string{networkTrait, vnicTrait}
		groups = append(groups, bandwidth)
	}
	packetRate := minimumRateGroup(port.ID, policy, domain.QoSRuleMinimumPacketRate, map[string]string{
		domain.QoSDirectionIngress: "NET_PACKET_RATE_IGR_KILOPACKET_PER_SEC",
		domain.QoSDirectionEgress:  "NET_PACKET_RATE_EGR_KILOPACKET_PER_SEC",
		domain.QoSDirectionAny:     "NET_PACKET_RATE_KILOPACKET_PER_SEC",
	})
	if len(packetRate.Resources) > 0 {
		packetRate.Required = []string{vnicTrait}
		groups = append(groups, packetRate)
	}
	return groups
}

func minimumRateGroup(
	portID string, policy domain.QoSPolicy, ruleType string, classes map[string]string,
) ResourceRequestGroup {
	group := ResourceRequestGroup{Resources: map[string]int{}}
	var ruleIDs []string
	for _, rule := range policy.Rules {
		if rule.Type != ruleType {
			continue
		}
		ruleIDs = append(ruleIDs, rule.ID)
		group.Resources[classes[rule.Direction]] = rule.MinKBps + rule.MinKPPS
	}
	slices.Sort(ruleIDs)
	group.ID = nameUUID(portID, strings.Join(ruleIDs, ":"))
	return group
}

func customTrait(name string) string {
	return "CUSTOM_" + strings.ToUpper(traitSeparator.ReplaceAllString(name, "_"))
}

// nameUUID returns the version 5 UUID of the name, as Neutron derives the ID of
// a request group.
//
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/placement/utils.py#L110-L119
func nameUUID(namespace, name string) string {
	seed, err := hex.DecodeString(strings.ReplaceAll(namespace, "-", ""))
	if err != nil {
		seed = []byte(namespace)
	}
	sum := sha1.Sum(append(seed, name...))
	sum[6] = sum[6]&0x0f | 0x50
	sum[8] = sum[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}
