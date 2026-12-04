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

func agentAvailabilityZones() []domain.AvailabilityZone {
	return []domain.AvailabilityZone{
		{
			Name:     domain.AgentAvailabilityZone,
			Resource: domain.AvailabilityZoneResourceNetwork,
			State:    domain.AvailabilityZoneAvailable,
		},
		{
			Name:     domain.AgentAvailabilityZone,
			Resource: domain.AvailabilityZoneResourceRouter,
			State:    domain.AvailabilityZoneAvailable,
		},
	}
}

func (s *Service) ListAvailabilityZones(filter AvailabilityZoneFilter) []domain.AvailabilityZone {
	zones := []domain.AvailabilityZone{}
	for _, zone := range agentAvailabilityZones() {
		if filter.matches(zone) {
			zones = append(zones, zone)
		}
	}
	return zones
}

func (s *Service) NetworkAvailabilityZones(network domain.Network) []string {
	return append([]string{}, network.AvailabilityZoneHints...)
}

func (s *Service) RouterAvailabilityZones(router domain.Router) []string {
	return append([]string{}, router.AvailabilityZoneHints...)
}

func normalizeAvailabilityZoneHints(resource string, hints []string) ([]string, error) {
	if len(hints) == 0 {
		return nil, nil
	}
	sorted := slices.Sorted(slices.Values(hints))
	for _, hint := range sorted {
		if !slices.ContainsFunc(agentAvailabilityZones(), func(zone domain.AvailabilityZone) bool {
			return zone.Name == hint && zone.Resource == resource
		}) {
			return nil, AvailabilityZoneNotFoundError{Name: hint}
		}
	}
	return sorted, nil
}
