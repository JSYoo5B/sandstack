package network

import (
	"errors"
	"fmt"
	"net/netip"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func (s *Service) VisibleNetworks(projectID string, allProjects bool) []domain.Network {
	return s.List(projectID, ListFilter{AllProjects: allProjects})
}

func (s *Service) VisibleFloatingIPs(projectID string, allProjects bool) []domain.FloatingIP {
	return s.ListFloatingIPs(projectID, FloatingIPListFilter{AllProjects: allProjects})
}

func (s *Service) AllocateFloatingIP(projectID, networkID string) (domain.FloatingIP, error) {
	floatingIP, err := s.CreateFloatingIP(projectID, FloatingIPCreate{NetworkID: networkID})
	switch {
	case err == nil:
		return floatingIP, nil
	case errors.Is(err, ErrFloatingIPOverQuota):
		return floatingIP, &domain.FloatingIPFailure{Kind: domain.FloatingIPOverQuota, Message: err.Error()}
	case errors.Is(err, ErrPortIPExhausted):
		return floatingIP, &domain.FloatingIPFailure{Kind: domain.FloatingIPExhausted, Message: err.Error()}
	case errors.Is(err, ErrFloatingIPNoIPv4Subnet):
		return floatingIP, &domain.FloatingIPFailure{
			Kind:    domain.FloatingIPBadRequest,
			Message: "Bad floatingip request: Network " + networkID + " does not contain any IPv4 subnet.",
		}
	default:
		return floatingIP, err
	}
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda6be0d1df62f8ba01d8f1ca9ea4f67a2bb/neutron_lib/exceptions/l3.py#L53-L64
func (s *Service) AssignFloatingIP(projectID, floatingIPID, portID string, fixedIP netip.Addr) error {
	floatingIP, err := s.GetFloatingIP(projectID, floatingIPID)
	if err != nil {
		return err
	}
	_, err = s.UpdateFloatingIP(projectID, floatingIPID, FloatingIPUpdate{PortID: &portID, FixedIP: fixedIP})
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrFloatingIPPortAlreadyAssociated):
		return &domain.FloatingIPFailure{Kind: domain.FloatingIPConflict, Message: fmt.Sprintf(
			"Cannot associate floating IP %s (%s) with port %s using fixed IP %s, "+
				"as that fixed IP already has a floating IP on external network %s.",
			floatingIP.FloatingAddress, floatingIP.ID, portID, fixedIP, floatingIP.FloatingNetworkID)}
	case errors.Is(err, ErrExternalGatewayForFloatingIPNotFound):
		return &domain.FloatingIPFailure{Message: s.unreachableMessage(floatingIP.FloatingNetworkID, portID, fixedIP)}
	default:
		return &domain.FloatingIPFailure{Message: err.Error()}
	}
}

func (s *Service) unreachableMessage(externalNetworkID, portID string, fixedIP netip.Addr) string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	subnetID := ""
	for _, address := range s.ports[portID].FixedIPs() {
		if address.Address == fixedIP {
			subnetID = address.SubnetID
		}
	}
	return fmt.Sprintf("External network %s is not reachable from subnet %s.  "+
		"Therefore, cannot associate Port %s with a Floating IP.", externalNetworkID, subnetID, portID)
}
