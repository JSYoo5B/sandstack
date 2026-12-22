package compute

import (
	"fmt"
	"net/netip"
	"slices"

	appnetwork "github.com/JSYoo5B/sandstack/internal/app/network"
	networkdomain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// AddFixedIP gives the server's first port on the network one more address.
// Nova casts the call to the compute host, so nothing the host finds reaches
// the client.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4963-L4967
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L2114-L2146
func (s *Servers) AddFixedIP(request ActionRequest, serverID, networkID string) error {
	return s.changeFixedIPs(request, serverID, func(projectID string, ports []networkdomain.Port) bool {
		subnets := s.networks.ListSubnets(projectID, appnetwork.SubnetListFilter{NetworkIDs: []string{networkID}})
		for _, port := range ports {
			if port.NetworkID != networkID {
				continue
			}
			requests := fixedIPRequests(port.FixedIPs())
			for _, subnet := range subnets {
				requests = append(requests, appnetwork.FixedIPRequest{SubnetID: subnet.ID})
				if _, err := s.networks.UpdatePort(
					port.ProjectID, port.ID, appnetwork.PortUpdate{FixedIPs: &requests},
				); err == nil {
					return true
				}
			}
		}
		return false
	})
}

// RemoveFixedIP takes the address from the server's port that holds it.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L2148-L2175
func (s *Servers) RemoveFixedIP(request ActionRequest, serverID, address string) error {
	target, err := netip.ParseAddr(address)
	if err != nil {
		return fmt.Errorf("parse the fixed address: %w", err)
	}
	return s.changeFixedIPs(request, serverID, func(_ string, ports []networkdomain.Port) bool {
		for _, port := range ports {
			held := port.FixedIPs()
			kept := slices.DeleteFunc(slices.Clone(held), func(fixed networkdomain.FixedIP) bool {
				return fixed.Address == target
			})
			if len(kept) == len(held) {
				continue
			}
			requests := fixedIPRequests(kept)
			_, _ = s.networks.UpdatePort(port.ProjectID, port.ID, appnetwork.PortUpdate{FixedIPs: &requests})
			return true
		}
		return false
	})
}

func (s *Servers) changeFixedIPs(
	request ActionRequest, serverID string, change func(string, []networkdomain.Port) bool,
) error {
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	if err := request.checkLock(record.server); err != nil {
		return err
	}
	if !record.server.Placed {
		return nil
	}
	ports := slices.DeleteFunc(
		s.networks.DevicePorts(record.server.ProjectID, serverID),
		func(port networkdomain.Port) bool { return port.DeviceOwner != networkdomain.DeviceOwnerCompute },
	)
	if change(record.server.ProjectID, ports) {
		record.server.UpdatedAt = s.compute.now().UTC()
	}
	return nil
}

func fixedIPRequests(addresses []networkdomain.FixedIP) []appnetwork.FixedIPRequest {
	requests := make([]appnetwork.FixedIPRequest, len(addresses))
	for i, fixed := range addresses {
		requests[i] = appnetwork.FixedIPRequest{SubnetID: fixed.SubnetID, Address: fixed.Address}
	}
	return requests
}
