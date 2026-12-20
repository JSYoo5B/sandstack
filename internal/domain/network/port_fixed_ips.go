package network

import (
	"cmp"
	"net/netip"
	"slices"
)

type FixedIP struct {
	SubnetID string
	Address  netip.Addr
}

func (p Port) FixedIPs() []FixedIP {
	if !p.FixedIP.IsValid() {
		return nil
	}
	return append([]FixedIP{{SubnetID: p.SubnetID, Address: p.FixedIP}}, p.ExtraFixedIPs...)
}

func (p *Port) SetFixedIPs(fixedIPs []FixedIP) {
	ordered := slices.Clone(fixedIPs)
	slices.SortStableFunc(ordered, func(a, b FixedIP) int {
		return cmp.Or(cmp.Compare(a.Address.String(), b.Address.String()), cmp.Compare(a.SubnetID, b.SubnetID))
	})
	p.SubnetID, p.FixedIP, p.ExtraFixedIPs = "", netip.Addr{}, nil
	if len(ordered) == 0 {
		return
	}
	p.SubnetID, p.FixedIP = ordered[0].SubnetID, ordered[0].Address
	if len(ordered) > 1 {
		p.ExtraFixedIPs = ordered[1:]
	}
}

func (p Port) HasFixedIP(address netip.Addr) bool {
	return slices.ContainsFunc(p.FixedIPs(), func(fixedIP FixedIP) bool { return fixedIP.Address == address })
}

func (p Port) UsesSubnet(subnetID string) bool {
	return slices.ContainsFunc(p.FixedIPs(), func(fixedIP FixedIP) bool { return fixedIP.SubnetID == subnetID })
}
