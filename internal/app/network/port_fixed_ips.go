package network

import (
	"errors"
	"net/netip"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type pendingFixedIP struct {
	subnet    domain.Subnet
	requested *netip.Addr
}

func (s *Service) allocatePortFixedIPs(
	network domain.Network, scope, portID, owner string, original []domain.FixedIP, requests []FixedIPRequest,
) ([]domain.FixedIP, error) {
	kept, added := splitPortFixedIPRequests(original, requests)
	pending := make([]pendingFixedIP, 0, len(added))
	for _, request := range added {
		subnet, requested, err := s.fixedIPSubnet(network, request, s.ports[portID].DeviceOwner)
		if err != nil {
			if stored, ok := s.subnets[request.SubnetID]; ok && scope != "" && !s.subnetInScope(stored, scope) &&
				errors.As(err, new(*FixedIPSubnetError)) {
				return nil, &FixedIPSubnetNotFoundError{SubnetID: request.SubnetID}
			}
			return nil, err
		}
		if subnet.CIDR == provisionalPDPrefix {
			requested = nil
		}
		if requested == nil && isAutoAddressSubnet(subnet) && !takesNoAutomaticAddress(owner) {
			continue
		}
		pending = append(pending, pendingFixedIP{subnet: subnet, requested: requested})
	}
	slices.SortStableFunc(pending, func(a, b pendingFixedIP) int {
		return boolOrder(a.requested == nil) - boolOrder(b.requested == nil)
	})

	used := make(map[string]map[netip.Addr]bool)
	allocated := slices.Clone(kept)
	for _, entry := range pending {
		addresses, ok := used[entry.subnet.ID]
		if !ok {
			addresses = s.usedSubnetAddresses(entry.subnet.ID, portID)
			for _, fixedIP := range kept {
				if fixedIP.SubnetID == entry.subnet.ID {
					addresses[fixedIP.Address] = true
				}
			}
			used[entry.subnet.ID] = addresses
		}
		address, err := selectPortAddress(entry.subnet, entry.requested, addresses)
		if err != nil {
			return nil, err
		}
		addresses[address] = true
		allocated = append(allocated, domain.FixedIP{SubnetID: entry.subnet.ID, Address: address})
	}
	return allocated, nil
}

func (s *Service) automaticPortFixedIPs(network domain.Network) ([]domain.FixedIP, error) {
	if len(network.SubnetIDs) == 0 {
		return nil, nil
	}
	var allocated []domain.FixedIP
	for _, version := range []int{4, 6} {
		fixedIP, found, err := s.automaticPortFixedIP(network, version)
		if err != nil {
			return nil, err
		}
		if found {
			allocated = append(allocated, fixedIP)
		}
	}
	return allocated, nil
}

func (s *Service) automaticPortFixedIP(network domain.Network, version int) (domain.FixedIP, bool, error) {
	candidates := false
	for _, subnetID := range network.SubnetIDs {
		subnet := s.subnets[subnetID]
		if prefixIPVersion(subnet.CIDR) != version || isAutoAddressSubnet(subnet) {
			continue
		}
		candidates = true
		address, err := selectPortAddress(subnet, nil, s.usedSubnetAddresses(subnetID, ""))
		if errors.Is(err, ErrPortIPExhausted) {
			continue
		}
		if err != nil {
			return domain.FixedIP{}, false, err
		}
		return domain.FixedIP{SubnetID: subnetID, Address: address}, true, nil
	}
	if candidates {
		return domain.FixedIP{}, false, &PortIPExhaustedError{NetworkID: network.ID}
	}
	return domain.FixedIP{}, false, nil
}

func splitPortFixedIPRequests(
	original []domain.FixedIP, requests []FixedIPRequest,
) ([]domain.FixedIP, []FixedIPRequest) {
	if len(original) == 0 {
		return nil, requests
	}
	remaining := slices.Clone(original)
	var kept []domain.FixedIP
	var added []FixedIPRequest
	for _, request := range requests {
		if !request.Address.IsValid() {
			continue
		}
		index := slices.IndexFunc(remaining, func(fixedIP domain.FixedIP) bool {
			return fixedIP.Address == request.Address
		})
		if index < 0 {
			added = append(added, request)
			continue
		}
		kept = append(kept, remaining[index])
		remaining = slices.Delete(remaining, index, index+1)
	}
	for _, request := range requests {
		if request.Address.IsValid() {
			continue
		}
		index := -1
		for i := len(remaining) - 1; i >= 0 && request.SubnetID != ""; i-- {
			if remaining[i].SubnetID == request.SubnetID {
				index = i
				break
			}
		}
		if index < 0 {
			added = append(added, request)
			continue
		}
		kept = append(kept, remaining[index])
		remaining = slices.Delete(remaining, index, index+1)
	}
	return kept, added
}

func (s *Service) usedSubnetAddresses(subnetID, exceptPortID string) map[netip.Addr]bool {
	used := make(map[netip.Addr]bool)
	for _, port := range s.ports {
		if port.ID == exceptPortID && exceptPortID != "" {
			continue
		}
		for _, fixedIP := range port.FixedIPs() {
			if fixedIP.SubnetID == subnetID {
				used[fixedIP.Address] = true
			}
		}
	}
	return used
}

func boolOrder(value bool) int {
	if value {
		return 1
	}
	return 0
}
