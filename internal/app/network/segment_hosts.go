package network

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrFixedIPsSegments = errors.New("Cannot allocate addresses from different segments.")

type HostNotConnectedError struct {
	Host      string
	NetworkID string
}

func (e *HostNotConnectedError) Error() string {
	return "Host " + e.Host + " is not connected to any segments on routed provider network '" +
		e.NetworkID + "'.  It should be connected to one."
}

type HostNotCompatibleError struct {
	Host   string
	PortID string
}

func (e *HostNotCompatibleError) Error() string {
	return "Host " + e.Host + " is not connected to a segment where the existing fixed_ips on port " +
		e.PortID + " will function given the routed network topology."
}

// hostReachesSegmentLocked reports the segment host mapping. The only host
// bridges every physical network, so it reaches the segments that name one.
//
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/drivers/ovn/mech_driver/mech_driver.py#L1656-L1669
func (s *Service) hostReachesSegmentLocked(host, segmentID string) bool {
	network, index, err := s.segmentLocked(segmentID)
	return err == nil && host == domain.BindingHost && stringValue(network.Segments[index].PhysicalNetwork) != ""
}

// candidateSubnetsLocked narrows the network to the subnets that may serve a
// port. The allocation is deferred when only subnets on segments qualify and
// the port has no host yet. configured marks a request for given fixed IPs.
//
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/subnet.py#L348-L525
func (s *Service) candidateSubnetsLocked(
	network domain.Network, deviceOwner, host string, requests []FixedIPRequest, configured bool,
) (domain.Network, bool, error) {
	routed := slices.ContainsFunc(network.SubnetIDs, func(id string) bool { return s.subnets[id].SegmentID != "" })
	narrowed, serviceErr := s.narrowToServiceSubnets(network, deviceOwner)
	if !routed {
		return narrowed, false, serviceErr
	}
	segmentID := ""
	anySegment := false
	if host == "" && configured {
		var err error
		segmentID, anySegment, err = s.requestedSegmentLocked(narrowed.SubnetIDs, requests)
		if err != nil {
			return domain.Network{}, false, err
		}
	}
	var candidates []string
	for _, id := range narrowed.SubnetIDs {
		segment := s.subnets[id].SegmentID
		var eligible bool
		if host == "" {
			eligible = anySegment || segment == segmentID
		} else {
			eligible = segment == "" || s.hostReachesSegmentLocked(host, segment)
		}
		if eligible {
			candidates = append(candidates, id)
		}
	}
	switch {
	case len(candidates) > 0:
		narrowed.SubnetIDs = candidates
		return narrowed, false, nil
	case host != "":
		return domain.Network{}, false, &HostNotConnectedError{Host: host, NetworkID: network.ID}
	case serviceErr != nil:
		return domain.Network{}, false, serviceErr
	}
	network.SubnetIDs = nil
	return network, true, nil
}

// NetworkL2Adjacent reports whether the first subnet of the network is off any
// segment.
//
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/segments/plugin.py#L95-L107
func (s *Service) NetworkL2Adjacent(networkID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := s.networks[networkID].SubnetIDs
	return len(ids) == 0 || s.subnets[ids[0]].SegmentID == ""
}

// requestedSegmentLocked finds the one segment of the requested fixed IPs. An
// entry that names no subnet keeps every subnet so allocation can report it.
func (s *Service) requestedSegmentLocked(subnetIDs []string, requests []FixedIPRequest) (string, bool, error) {
	var segments []string
	for _, request := range requests {
		index := slices.IndexFunc(subnetIDs, func(id string) bool {
			if request.SubnetID != "" {
				return id == request.SubnetID
			}
			return request.Address.IsValid() && s.subnets[id].CIDR.Contains(request.Address)
		})
		if index < 0 {
			if request.SubnetID != "" || request.Address.IsValid() {
				return "", true, nil
			}
			continue
		}
		if segment := s.subnets[subnetIDs[index]].SegmentID; !slices.Contains(segments, segment) {
			segments = append(segments, segment)
		}
		if len(segments) > 1 {
			return "", false, ErrFixedIPsSegments
		}
	}
	if len(segments) == 0 {
		return "", false, nil
	}
	return segments[0], false, nil
}

// portSubnetsLocked lists the candidate subnets of a port from its host, its
// addresses, and the fixed IPs a request names.
func (s *Service) portSubnetsLocked(port domain.Port, requests ...FixedIPRequest) (domain.Network, error) {
	requests = slices.Clone(requests)
	for _, fixedIP := range port.FixedIPs() {
		requests = append(requests, FixedIPRequest{SubnetID: fixedIP.SubnetID, Address: fixedIP.Address})
	}
	network, _, err := s.candidateSubnetsLocked(
		s.networks[port.NetworkID], port.DeviceOwner, port.Binding.Host, requests, true)
	return network, err
}

// bindPortHostLocked allocates the addresses of a deferred port that gets its
// first host and checks that the addresses of other ports work on a new host.
//
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_backend_mixin.py#L713-L780
func (s *Service) bindPortHostLocked(port *domain.Port, oldHost string) error {
	host := port.Binding.Host
	if host == "" || host == oldHost {
		return nil
	}
	current := port.FixedIPs()
	deferred := len(current) == 0 && port.IPAllocation == domain.IPAllocationDeferred && oldHost == ""
	if len(current) == 0 && !deferred {
		return nil
	}
	network, _, err := s.candidateSubnetsLocked(
		s.networks[port.NetworkID], port.DeviceOwner, host, nil, false)
	if err != nil {
		return err
	}
	if !deferred {
		for _, fixedIP := range current {
			if !slices.Contains(network.SubnetIDs, fixedIP.SubnetID) {
				return &HostNotCompatibleError{Host: host, PortID: port.ID}
			}
		}
		return nil
	}
	fixedIPs, err := s.automaticPortFixedIPs(network)
	if err != nil {
		return err
	}
	port.SetFixedIPs(fixedIPs)
	automatic, err := s.automaticAddresses("", *port)
	if err != nil {
		return err
	}
	s.setAutomaticAddresses(port, automatic)
	return nil
}
