package network

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrSubnetOnboardNotOwner = errors.New("network belongs to another project")

type SubnetOnboardConflictError struct {
	SubnetID     string
	CIDR         netip.Prefix
	SubnetPoolID string
}

func (e *SubnetOnboardConflictError) Error() string {
	return fmt.Sprintf("Onboarding subnet %s: %s conflicts with allocated prefixes in subnet pool %s",
		e.SubnetID, e.CIDR, e.SubnetPoolID)
}

// OnboardNetworkSubnets moves a network's subnets of the pool's IP version
// into the pool and adds their CIDRs to its prefixes.
func (s *Service) OnboardNetworkSubnets(
	projectID string, caller Caller, poolID, networkID string, ifMatch ...*RevisionMatch,
) ([]domain.Subnet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	original, ok := s.subnetPools[poolID]
	if !ok || !s.visibleSubnetPool(original, projectID) {
		return nil, ErrSubnetPoolNotFound
	}
	network, ok := s.networks[networkID]
	if !ok || !caller.Admin && !s.visibleNetwork(network, caller.ProjectID) {
		return nil, &NetworkNotFoundError{ID: networkID}
	}
	if !caller.Admin && network.ProjectID != caller.ProjectID {
		return nil, ErrSubnetOnboardNotOwner
	}
	scope := caller.ProjectID
	if caller.Admin {
		scope = ""
	}
	var onboarded []domain.Subnet
	for _, subnetID := range s.scopedSubnetsLocked(network, scope).SubnetIDs {
		if subnet := s.subnets[subnetID]; prefixIPVersion(subnet.CIDR) == original.IPVersion {
			onboarded = append(onboarded, subnet)
		}
	}
	slices.SortFunc(onboarded, func(a, b domain.Subnet) int { return strings.Compare(a.ID, b.ID) })
	var allocated []netip.Prefix
	for _, subnet := range s.subnets {
		if subnet.SubnetPoolID == poolID && (scope == "" || s.subnetInScope(subnet, scope)) {
			allocated = append(allocated, subnet.CIDR)
		}
	}
	prefixes := slices.Clone(original.Prefixes)
	for _, subnet := range onboarded {
		if prefixesOverlap(allocated, []netip.Prefix{subnet.CIDR}) {
			return nil, &SubnetOnboardConflictError{SubnetID: subnet.ID, CIDR: subnet.CIDR, SubnetPoolID: poolID}
		}
		prefixes = append(prefixes, subnet.CIDR)
	}
	change := SubnetPoolUpdate{Prefixes: prefixes}
	if _, err := s.updateSubnetPoolLocked(caller, original, change, ifMatch...); err != nil {
		return nil, err
	}
	for i, subnet := range onboarded {
		updated := subnet
		updated.SubnetPoolID = poolID
		s.reviseIfChanged(subnet, updated, &updated.StandardAttributes)
		s.subnets[updated.ID] = updated
		onboarded[i] = updated
	}
	return onboarded, nil
}
