package network

import (
	"cmp"
	"encoding/json"
	"net/netip"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type SortKey struct {
	Field      string
	Descending bool
}

type sortFields[T any] map[string]func(T, T) int

// compare applies the keys in turn and breaks ties by ascending ID.
func (f sortFields[T]) compare(keys []SortKey, id func(T) string) func(T, T) int {
	keys = firstSortKeys(keys)
	return func(a, b T) int {
		for _, key := range keys {
			compare := f[key.Field]
			if key.Field == "id" {
				compare = byValue(id)
			}
			if compare == nil {
				continue
			}
			if result := compare(a, b); result != 0 {
				if key.Descending {
					return -result
				}
				return result
			}
		}
		return strings.Compare(id(a), id(b))
	}
}

// firstSortKeys drops repeated keys, since only the first decides the order.
func firstSortKeys(keys []SortKey) []SortKey {
	seen := make(map[string]bool)
	var first []SortKey
	for _, key := range keys {
		if !seen[key.Field] {
			seen[key.Field] = true
			first = append(first, key)
		}
	}
	return first
}

func byValue[T any, V cmp.Ordered](value func(T) V) func(T, T) int {
	return func(a, b T) int { return cmp.Compare(value(a), value(b)) }
}

func byBool[T any](value func(T) bool) func(T, T) int {
	return byValue(func(item T) int {
		if value(item) {
			return 1
		}
		return 0
	})
}

func byOptional[T any](value func(T) *int) func(T, T) int {
	return func(a, b T) int {
		first, second := value(a), value(b)
		if first == nil || second == nil {
			return byBool(func(item *int) bool { return item != nil })(first, second)
		}
		return cmp.Compare(*first, *second)
	}
}

func addressText(address netip.Addr) string {
	if !address.IsValid() {
		return ""
	}
	return address.String()
}

func hintsText(hints []string) string {
	encoded, _ := json.Marshal(append([]string{}, hints...))
	return string(encoded)
}

func prefixText(prefix netip.Prefix) string {
	if !prefix.IsValid() {
		return ""
	}
	return prefix.String()
}

var (
	networkSortFields = sortFields[domain.Network]{
		"name":           byValue(func(n domain.Network) string { return n.Name }),
		"admin_state_up": byBool(func(n domain.Network) bool { return !n.AdminDown }),
		"status":         byBool(func(n domain.Network) bool { return n.Down }),
		"project_id":     byValue(func(n domain.Network) string { return n.ProjectID }),
		"tenant_id":      byValue(func(n domain.Network) string { return n.ProjectID }),
		"mtu":            byValue(domain.Network.MTU),
		"availability_zone_hints": byValue(func(n domain.Network) string {
			return hintsText(n.AvailabilityZoneHints)
		}),
	}
	subnetSortFields = sortFields[domain.Subnet]{
		"name":          byValue(func(s domain.Subnet) string { return s.Name }),
		"ip_version":    byBool(func(s domain.Subnet) bool { return s.CIDR.Addr().Is6() }),
		"network_id":    byValue(func(s domain.Subnet) string { return s.NetworkID }),
		"subnetpool_id": byValue(func(s domain.Subnet) string { return s.SubnetPoolID }),
		"segment_id":    byValue(func(s domain.Subnet) string { return s.SegmentID }),
		"cidr":          byValue(func(s domain.Subnet) string { return prefixText(s.CIDR) }),
		"gateway_ip":    byValue(func(s domain.Subnet) string { return addressText(s.Gateway) }),
		"project_id":    byValue(func(s domain.Subnet) string { return s.ProjectID }),
		"tenant_id":     byValue(func(s domain.Subnet) string { return s.ProjectID }),
		"enable_dhcp":   byBool(func(s domain.Subnet) bool { return s.EnableDHCP }),
		"ipv6_ra_mode":  byValue(func(s domain.Subnet) string { return s.IPv6RAMode }),
		"ipv6_address_mode": byValue(func(s domain.Subnet) string {
			return s.IPv6AddressMode
		}),
	}
	portSortFields = sortFields[domain.Port]{
		"name":           byValue(func(p domain.Port) string { return p.Name }),
		"network_id":     byValue(func(p domain.Port) string { return p.NetworkID }),
		"admin_state_up": byBool(func(p domain.Port) bool { return !p.AdminDown }),
		"mac_address":    byValue(func(p domain.Port) string { return p.MACAddress }),
		"device_id":      byValue(func(p domain.Port) string { return p.DeviceID }),
		"device_owner":   byValue(func(p domain.Port) string { return p.DeviceOwner }),
		"project_id":     byValue(func(p domain.Port) string { return p.ProjectID }),
		"tenant_id":      byValue(func(p domain.Port) string { return p.ProjectID }),
		"status":         byValue(domain.Port.Status),
		"ip_allocation": byValue(func(p domain.Port) string {
			return cmp.Or(p.IPAllocation, domain.IPAllocationImmediate)
		}),
	}
	routerSortFields = sortFields[domain.Router]{
		"name":           byValue(func(r domain.Router) string { return r.Name }),
		"admin_state_up": byBool(func(r domain.Router) bool { return r.AdminStateUp }),
		"enable_snat":    byBool(routerSNAT),
		"project_id":     byValue(func(r domain.Router) string { return r.ProjectID }),
		"tenant_id":      byValue(func(r domain.Router) string { return r.ProjectID }),
	}
	floatingIPSortFields = sortFields[domain.FloatingIP]{
		"router_id":           byValue(func(f domain.FloatingIP) string { return f.RouterID }),
		"floating_ip_address": byValue(func(f domain.FloatingIP) string { return addressText(f.FloatingAddress) }),
		"floating_network_id": byValue(func(f domain.FloatingIP) string { return f.FloatingNetworkID }),
		"fixed_ip_address":    byValue(func(f domain.FloatingIP) string { return addressText(f.FixedIP) }),
		"project_id":          byValue(func(f domain.FloatingIP) string { return f.ProjectID }),
		"tenant_id":           byValue(func(f domain.FloatingIP) string { return f.ProjectID }),
		"status":              byValue(func(f domain.FloatingIP) string { return f.Status }),
	}
	securityGroupSortFields = sortFields[domain.SecurityGroup]{
		"name":       byValue(func(g domain.SecurityGroup) string { return g.Name }),
		"project_id": byValue(func(g domain.SecurityGroup) string { return g.ProjectID }),
		"tenant_id":  byValue(func(g domain.SecurityGroup) string { return g.ProjectID }),
	}
	securityGroupRuleSortFields = sortFields[SecurityGroupRuleDetail]{
		"security_group_id": byValue(func(d SecurityGroupRuleDetail) string { return d.GroupID }),
		"remote_group_id":   byValue(func(d SecurityGroupRuleDetail) string { return d.Rule.RemoteGroupID }),
		"direction":         byValue(func(d SecurityGroupRuleDetail) string { return d.Rule.Direction }),
		"protocol":          byValue(func(d SecurityGroupRuleDetail) string { return d.Rule.Protocol }),
		"port_range_min":    byOptional(func(d SecurityGroupRuleDetail) *int { return d.Rule.PortRangeMin }),
		"port_range_max":    byOptional(func(d SecurityGroupRuleDetail) *int { return d.Rule.PortRangeMax }),
		"ethertype":         byValue(func(d SecurityGroupRuleDetail) string { return d.Rule.EtherType }),
		"remote_ip_prefix":  byValue(func(d SecurityGroupRuleDetail) string { return prefixText(d.Rule.RemoteIPPrefix) }),
		"remote_address_group_id": byValue(func(d SecurityGroupRuleDetail) string {
			return d.Rule.RemoteAddressGroupID
		}),
		"normalized_cidr": byValue(func(d SecurityGroupRuleDetail) string {
			return prefixText(d.Rule.RemoteIPPrefix.Masked())
		}),
		"project_id": byValue(func(d SecurityGroupRuleDetail) string { return d.ProjectID }),
		"tenant_id":  byValue(func(d SecurityGroupRuleDetail) string { return d.ProjectID }),
	}
	defaultSecurityGroupRuleSortFields = sortFields[domain.SecurityGroupDefaultRule]{
		"remote_group_id": byValue(func(t domain.SecurityGroupDefaultRule) string { return t.Rule.RemoteGroupID }),
		"remote_address_group_id": byValue(func(t domain.SecurityGroupDefaultRule) string {
			return t.Rule.RemoteAddressGroupID
		}),
		"direction":      byValue(func(t domain.SecurityGroupDefaultRule) string { return t.Rule.Direction }),
		"protocol":       byValue(func(t domain.SecurityGroupDefaultRule) string { return t.Rule.Protocol }),
		"port_range_min": byOptional(func(t domain.SecurityGroupDefaultRule) *int { return t.Rule.PortRangeMin }),
		"port_range_max": byOptional(func(t domain.SecurityGroupDefaultRule) *int { return t.Rule.PortRangeMax }),
		"ethertype":      byValue(func(t domain.SecurityGroupDefaultRule) string { return t.Rule.EtherType }),
		"remote_ip_prefix": byValue(func(t domain.SecurityGroupDefaultRule) string {
			return prefixText(t.Rule.RemoteIPPrefix)
		}),
	}
	addressScopeSortFields = sortFields[domain.AddressScope]{
		"name":       byValue(func(s domain.AddressScope) string { return s.Name }),
		"ip_version": byValue(func(s domain.AddressScope) int { return s.IPVersion }),
		"project_id": byValue(func(s domain.AddressScope) string { return s.ProjectID }),
		"tenant_id":  byValue(func(s domain.AddressScope) string { return s.ProjectID }),
	}
	addressGroupSortFields = sortFields[domain.AddressGroup]{
		"name":        byValue(func(g domain.AddressGroup) string { return g.Name }),
		"description": byValue(func(g domain.AddressGroup) string { return g.Description }),
		"project_id":  byValue(func(g domain.AddressGroup) string { return g.ProjectID }),
	}
	subnetPoolSortFields = sortFields[domain.SubnetPool]{
		"address_scope_id":  byValue(func(p domain.SubnetPool) string { return p.AddressScopeID }),
		"name":              byValue(func(p domain.SubnetPool) string { return p.Name }),
		"project_id":        byValue(func(p domain.SubnetPool) string { return p.ProjectID }),
		"tenant_id":         byValue(func(p domain.SubnetPool) string { return p.ProjectID }),
		"default_quota":     byOptional(func(p domain.SubnetPool) *int { return p.DefaultQuota }),
		"ip_version":        byValue(func(p domain.SubnetPool) int { return p.IPVersion }),
		"default_prefixlen": byValue(func(p domain.SubnetPool) int { return p.DefaultPrefixLen }),
		"min_prefixlen":     byValue(func(p domain.SubnetPool) int { return p.MinPrefixLen }),
		"max_prefixlen":     byValue(func(p domain.SubnetPool) int { return p.MaxPrefixLen }),
		"is_default":        byBool(func(p domain.SubnetPool) bool { return p.IsDefault }),
	}
	portForwardingSortFields = sortFields[domain.PortForwarding]{
		"protocol": byValue(func(f domain.PortForwarding) string { return f.Protocol }),
	}
	trunkSortFields = sortFields[domain.Trunk]{
		"admin_state_up": byBool(func(t domain.Trunk) bool { return !t.AdminDown }),
		"name":           byValue(func(t domain.Trunk) string { return t.Name }),
		"project_id":     byValue(func(t domain.Trunk) string { return t.ProjectID }),
		"tenant_id":      byValue(func(t domain.Trunk) string { return t.ProjectID }),
		"port_id":        byValue(func(t domain.Trunk) string { return t.PortID }),
		"status":         byValue(func(t domain.Trunk) string { return t.Status }),
	}
	qosRuleSortFields = sortFields[domain.QoSRule]{
		"max_kbps":       byValue(func(r domain.QoSRule) int { return r.MaxKBps }),
		"max_burst_kbps": byValue(func(r domain.QoSRule) int { return r.MaxBurstKBps }),
		"min_kbps":       byValue(func(r domain.QoSRule) int { return r.MinKBps }),
		"max_kpps":       byValue(func(r domain.QoSRule) int { return r.MaxKPPS }),
		"max_burst_kpps": byValue(func(r domain.QoSRule) int { return r.MaxBurstKPPS }),
		"min_kpps":       byValue(func(r domain.QoSRule) int { return r.MinKPPS }),
		"dscp_mark":      byValue(func(r domain.QoSRule) int { return r.DSCPMark }),
		"direction":      byValue(func(r domain.QoSRule) string { return r.Direction }),
	}
	agentSortFields = sortFields[domain.Agent]{
		"agent_type":          byValue(func(a domain.Agent) string { return a.Type }),
		"binary":              byValue(func(a domain.Agent) string { return a.Binary }),
		"topic":               byValue(func(a domain.Agent) string { return a.Topic }),
		"host":                byValue(func(a domain.Agent) string { return a.Host }),
		"admin_state_up":      byBool(func(a domain.Agent) bool { return !a.AdminDown }),
		"created_at":          byValue(func(a domain.Agent) int64 { return a.CreatedAt.Unix() }),
		"started_at":          byValue(func(a domain.Agent) int64 { return a.StartedAt.Unix() }),
		"heartbeat_timestamp": byValue(func(a domain.Agent) int64 { return a.HeartbeatAt.Unix() }),
		"description": byValue(func(a domain.Agent) string {
			if a.Description == nil {
				return ""
			}
			return *a.Description
		}),
	}
	segmentSortFields = sortFields[SegmentView]{
		"network_id":   byValue(func(s SegmentView) string { return s.NetworkID }),
		"network_type": byValue(func(s SegmentView) string { return s.NetworkType }),
		"physical_network": byValue(func(s SegmentView) string {
			return stringValue(s.PhysicalNetwork)
		}),
		"segmentation_id": byValue(func(s SegmentView) int {
			if s.SegmentationID == nil {
				return 0
			}
			return *s.SegmentationID
		}),
		"name": byValue(func(s SegmentView) string { return stringValue(s.Name) }),
	}
	qosPolicySortFields = sortFields[domain.QoSPolicy]{
		"name":       byValue(func(p domain.QoSPolicy) string { return p.Name }),
		"project_id": byValue(func(p domain.QoSPolicy) string { return p.ProjectID }),
		"tenant_id":  byValue(func(p domain.QoSPolicy) string { return p.ProjectID }),
	}
)
