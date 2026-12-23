package network

import (
	"errors"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const (
	routedServiceType = "network:routed"
	maxPeerHostRoutes = 20
)

type HostRoutesExhaustedError struct{ SubnetID string }

func (e *HostRoutesExhaustedError) Error() string {
	return "Unable to complete operation for " + e.SubnetID +
		". The number of host routes exceeds the limit " + strconv.Itoa(maxPeerHostRoutes) + "."
}

// ErrSubnetSegmentMissing is the unhandled failure Neutron raises when an
// update names a segment that does not exist.
var ErrSubnetSegmentMissing = errors.New("the updated segment does not exist")

type SubnetSegmentProblem int

const (
	SubnetSegmentUnknown SubnetSegmentProblem = iota
	SubnetSegmentsMixed
	SubnetSegmentChange
	SubnetSegmentMultiple
	SubnetSegmentOtherNetwork
)

type SubnetSegmentError struct {
	Problem   SubnetSegmentProblem
	NetworkID string
	SegmentID string
}

func (e *SubnetSegmentError) Error() string { return "the subnet segment association is not allowed" }

type SegmentInUseError struct{ SubnetIDs []string }

func (e *SegmentInUseError) Error() string {
	return "The segment is still associated with subnet(s) " + strings.Join(e.SubnetIDs, ", ")
}

func (s *Service) segmentSubnetsLocked(segmentID string) []string {
	var ids []string
	for _, id := range slices.Sorted(maps.Keys(s.subnets)) {
		if s.subnets[id].SegmentID == segmentID {
			ids = append(ids, id)
		}
	}
	return ids
}

// subnetSegmentsLocked lists the segment of every subnet of the network except
// the routed network subnets.
func (s *Service) subnetSegmentsLocked(network domain.Network) []string {
	var segments []string
	for _, id := range network.SubnetIDs {
		if subnet := s.subnets[id]; !slices.Contains(subnet.ServiceTypes, routedServiceType) {
			segments = append(segments, subnet.SegmentID)
		}
	}
	return segments
}

func mixedSegments(segments []string) bool {
	return slices.Contains(segments, "") && slices.ContainsFunc(segments, func(id string) bool { return id != "" })
}

func (s *Service) checkNewSubnetSegmentLocked(
	network domain.Network, segmentID string, serviceTypes []string,
) error {
	refuse := func(problem SubnetSegmentProblem) error {
		return &SubnetSegmentError{Problem: problem, NetworkID: network.ID, SegmentID: segmentID}
	}
	var owner domain.Network
	if segmentID != "" {
		found, _, err := s.segmentLocked(segmentID)
		if err != nil {
			return refuse(SubnetSegmentUnknown)
		}
		owner = found
	}
	segments := s.subnetSegmentsLocked(network)
	if !slices.Contains(serviceTypes, routedServiceType) {
		segments = append(segments, segmentID)
	}
	if mixedSegments(segments) {
		return refuse(SubnetSegmentsMixed)
	}
	if segmentID != "" && owner.ID != network.ID {
		return refuse(SubnetSegmentOtherNetwork)
	}
	return nil
}

func (s *Service) checkSubnetSegmentUpdateLocked(subnet domain.Subnet, segmentID string) error {
	network := s.networks[subnet.NetworkID]
	segments := s.subnetSegmentsLocked(network)
	refuse := func(problem SubnetSegmentProblem) error {
		return &SubnetSegmentError{Problem: problem, NetworkID: network.ID, SegmentID: segmentID}
	}
	if mixedSegments(segments) {
		return refuse(SubnetSegmentsMixed)
	}
	if subnet.SegmentID != segmentID {
		if len(segments) > 1 {
			return refuse(SubnetSegmentsMixed)
		}
		if !slices.Contains(segments, "") && !slices.Contains(segments, segmentID) {
			return refuse(SubnetSegmentChange)
		}
		if len(network.Segments) > 1 {
			return refuse(SubnetSegmentMultiple)
		}
	}
	if segmentID == "" {
		return nil
	}
	owner, _, err := s.segmentLocked(segmentID)
	if err != nil {
		return ErrSubnetSegmentMissing
	}
	if owner.ID != network.ID {
		return refuse(SubnetSegmentOtherNetwork)
	}
	return nil
}

// peerSubnetsLocked returns the subnets of the network that are reached through
// a route from the given subnet.
func (s *Service) peerSubnetsLocked(subnet domain.Subnet) []domain.Subnet {
	var peers []domain.Subnet
	for _, id := range s.networks[subnet.NetworkID].SubnetIDs {
		peer := s.subnets[id]
		if peer.ID != subnet.ID && peer.SegmentID != subnet.SegmentID &&
			peer.CIDR.Addr().Is4() == subnet.CIDR.Addr().Is4() {
			peers = append(peers, peer)
		}
	}
	return peers
}

// peerHostRoutesLocked adds a route through the subnet's gateway to each peer
// that no given route covers, after replacing the routes of an old gateway.
func (s *Service) peerHostRoutesLocked(
	subnet domain.Subnet, routes []domain.SubnetHostRoute, oldGateway netip.Addr,
) []domain.SubnetHostRoute {
	result := slices.Clone(routes)
	covering := make([]netip.Prefix, 0, len(routes))
	for _, route := range routes {
		covering = append(covering, route.Destination)
	}
	for _, peer := range s.peerSubnetsLocked(subnet) {
		if oldGateway.IsValid() {
			old := domain.SubnetHostRoute{Destination: peer.CIDR, NextHop: oldGateway}
			if index := slices.Index(result, old); index >= 0 {
				result = slices.Delete(result, index, index+1)
				if index := slices.Index(covering, peer.CIDR); index >= 0 {
					covering = slices.Delete(covering, index, index+1)
				}
			}
		}
		if !subnet.Gateway.IsValid() || slices.ContainsFunc(covering, func(prefix netip.Prefix) bool {
			return prefix.Bits() <= peer.CIDR.Bits() && prefix.Contains(peer.CIDR.Addr())
		}) {
			continue
		}
		result = append(result, domain.SubnetHostRoute{Destination: peer.CIDR, NextHop: subnet.Gateway})
	}
	return result
}

func sameRoutes(left, right []domain.SubnetHostRoute) bool {
	contains := func(routes, others []domain.SubnetHostRoute) bool {
		return !slices.ContainsFunc(others, func(route domain.SubnetHostRoute) bool {
			return !slices.Contains(routes, route)
		})
	}
	return contains(left, right) && contains(right, left)
}

// refreshPeerHostRoutesLocked updates the other subnets of a routed network
// after a subnet was added or, with a deleted CIDR, removed.
func (s *Service) refreshPeerHostRoutesLocked(networkID string, deleted netip.Prefix) {
	for _, id := range s.networks[networkID].SubnetIDs {
		subnet := s.subnets[id]
		routes := slices.Clone(subnet.HostRoutes)
		if deleted.IsValid() {
			gone := domain.SubnetHostRoute{Destination: deleted, NextHop: subnet.Gateway}
			if index := slices.Index(routes, gone); index >= 0 {
				routes = slices.Delete(routes, index, index+1)
			}
		}
		routes = s.peerHostRoutesLocked(subnet, routes, netip.Addr{})
		if sameRoutes(subnet.HostRoutes, routes) {
			continue
		}
		if len(routes) > maxPeerHostRoutes {
			return
		}
		subnet.HostRoutes = routes
		s.revise(&subnet.StandardAttributes)
		s.subnets[id] = subnet
		network := s.networks[networkID]
		s.revise(&network.StandardAttributes)
		s.networks[networkID] = network
	}
}
