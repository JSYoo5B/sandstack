package network

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrAvailabilityZoneNotFound = errors.New("availability zone not found")

type AvailabilityZoneNotFoundError struct {
	Name string
}

func (e AvailabilityZoneNotFoundError) Error() string {
	return "availability zone " + e.Name + " not found"
}

func (e AvailabilityZoneNotFoundError) Is(target error) bool {
	return target == ErrAvailabilityZoneNotFound
}

type AvailabilityZoneFilter struct {
	Names     []string
	Resources []string
	States    []string
}

func (f AvailabilityZoneFilter) matches(zone domain.AvailabilityZone) bool {
	return matchesAnyValue(f.Names, zone.Name) && matchesAnyValue(f.Resources, zone.Resource) &&
		matchesAnyValue(f.States, zone.State)
}

func matchesAnyValue(values []string, value string) bool {
	return values == nil || slices.Contains(values, value)
}

// agentAvailabilityZones derives the zones from the DHCP and gateway agents. A zone
// is available while one of its agents is administratively up. The caller
// holds the lock.
func (s *Service) agentAvailabilityZones() []domain.AvailabilityZone {
	zones := []domain.AvailabilityZone{}
	for _, agent := range s.agents {
		resource := domain.AvailabilityZoneResourceNetwork
		if agent.Type == domain.AgentTypeOVNGateway {
			resource = domain.AvailabilityZoneResourceRouter
		}
		index := slices.IndexFunc(zones, func(zone domain.AvailabilityZone) bool {
			return zone.Name == agent.AvailabilityZone && zone.Resource == resource
		})
		if index < 0 {
			index = len(zones)
			zones = append(zones, domain.AvailabilityZone{
				Name: agent.AvailabilityZone, Resource: resource, State: domain.AvailabilityZoneUnavailable,
			})
		}
		if !agent.AdminDown {
			zones[index].State = domain.AvailabilityZoneAvailable
		}
	}
	return zones
}

func (s *Service) ListAvailabilityZones(filter AvailabilityZoneFilter) []domain.AvailabilityZone {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return slices.DeleteFunc(s.agentAvailabilityZones(), func(zone domain.AvailabilityZone) bool {
		return !filter.matches(zone)
	})
}

func (s *Service) NetworkAvailabilityZones(network domain.Network) []string {
	return append([]string{}, network.AvailabilityZoneHints...)
}

func (s *Service) RouterAvailabilityZones(router domain.Router) []string {
	return append([]string{}, router.AvailabilityZoneHints...)
}

func (s *Service) normalizeAvailabilityZoneHints(resource string, hints []string) ([]string, error) {
	if len(hints) == 0 {
		return nil, nil
	}
	sorted := slices.Sorted(slices.Values(hints))
	for _, hint := range sorted {
		if !slices.ContainsFunc(s.agentAvailabilityZones(), func(zone domain.AvailabilityZone) bool {
			return zone.Name == hint && zone.Resource == resource
		}) {
			return nil, AvailabilityZoneNotFoundError{Name: hint}
		}
	}
	return sorted, nil
}
