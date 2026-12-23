package network

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// subnetInScope follows Neutron's subnet query, which owning the network does
// not widen.
//
// https://github.com/openstack/neutron-lib/blob/d0a1dda6/neutron_lib/db/model_query.py#L134-L170
func (s *Service) subnetInScope(subnet domain.Subnet, projectID string) bool {
	return subnet.ProjectID == projectID || s.networkSharedWith(subnet.NetworkID, projectID) ||
		s.networkExternalTo(s.networks[subnet.NetworkID], projectID)
}

// scopedSubnetsLocked keeps the subnets a project's query returns. An empty
// projectID is unscoped.
func (s *Service) scopedSubnetsLocked(network domain.Network, projectID string) domain.Network {
	if projectID != "" {
		network.SubnetIDs = slices.DeleteFunc(slices.Clone(network.SubnetIDs), func(id string) bool {
			return !s.subnetInScope(s.subnets[id], projectID)
		})
	}
	return network
}
