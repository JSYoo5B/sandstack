package compute

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

// DefaultAvailabilityZone is the zone of the single fixture compute host.
const DefaultAvailabilityZone = "nova"

// ComputeHost names the single compute host that runs placed servers.
const ComputeHost = "sandstack"

var (
	ErrAvailabilityZoneUnavailable = errors.New("compute availability zone unavailable")
	ErrComputeHostNotFound         = errors.New("compute host not found")
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1267-L1307
func (s *Service) checkRequestedDestination(host, node string) error {
	missing := ""
	switch {
	case host != "" && (s.computeHost.gone() || host != ComputeHost || (node != "" && node != ComputeHost)):
		missing = host
	case host == "" && node != "" && node != ComputeHost:
		missing = node
	}
	if missing != "" {
		return createError(ErrComputeHostNotFound, "Compute host %s could not be found.", missing)
	}
	return nil
}

// ListAvailabilityZones returns the zones of the compute services. A zone
// whose services are all disabled is not available.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/availability_zones.py#L108-L158
func (s *Service) ListAvailabilityZones() []domain.AvailabilityZone {
	if s.computeHost.gone() {
		return []domain.AvailabilityZone{}
	}
	return []domain.AvailabilityZone{{Name: s.hostZone(), Available: s.computeHost.enabled()}}
}

func (s *Service) checkAvailabilityZone(zone string) error {
	if zone == "" {
		return nil
	}
	for _, available := range s.ListAvailabilityZones() {
		if available.Available && available.Name == zone {
			return nil
		}
	}
	return createError(ErrAvailabilityZoneUnavailable, "The requested availability zone is not available")
}
