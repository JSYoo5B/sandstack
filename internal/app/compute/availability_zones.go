package compute

import (
	"errors"
	"strings"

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

// forcedZone drops a requested zone that a forced destination contradicts.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L592-L668
func (s *Service) forcedZone(spec ServerCreate) string {
	if !spec.Forced() {
		return spec.Zone
	}
	zone := DefaultAvailabilityZone
	if spec.ForcedHost != nil && *spec.ForcedHost == ComputeHost {
		zone = s.hostZone()
	}
	if spec.Zone != zone {
		return ""
	}
	return zone
}

// missesDestination reports that the scheduler finds no host for a forced
// host, a forced node, or a zone the API did not check.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/host_manager.py#L511-L542
func (s *Service) missesDestination(spec ServerCreate) bool {
	if spec.ForcedHost != nil && *spec.ForcedHost != "" && !strings.EqualFold(*spec.ForcedHost, ComputeHost) {
		return true
	}
	if spec.ForcedNode != "" && spec.ForcedNode != ComputeHost {
		return true
	}
	return spec.Zone != "" && spec.Zone != s.hostZone()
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
