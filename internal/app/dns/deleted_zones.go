package dns

import (
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

// deletedZoneAge is how long Designate keeps the row of a deleted zone.
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/conf/producer.py#L122-L132
const deletedZoneAge = 604800 * time.Second

type deletedZone struct {
	zone domain.Zone
	at   time.Time
}

// keepDeletedZone remembers a zone that is about to be removed. Designate only
// flags the row, and does not look at the flag when it reads a list marker, so
// a client can delete one page of zones and then ask for the next.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/storage/sqlalchemy/base.py#L534-L554
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/storage/sqlalchemy/utils.py#L121-L131
func (s *Service) keepDeletedZone(id string) {
	zone, found := s.zones[id]
	if !found {
		return
	}
	now := s.now()
	for old, deleted := range s.deletedZones {
		if now.Sub(deleted.at) > deletedZoneAge {
			delete(s.deletedZones, old)
		}
	}
	kept := *zone
	kept.Status = "DELETED"
	s.deletedZones[id] = &deletedZone{zone: kept, at: now}
}

// zoneMarkers holds the zones the marker of a list may name.
func (s *Service) zoneMarkers(query ListQuery) map[string]*domain.Zone {
	if query.Marker == nil {
		return s.zones
	}
	id := canonicalID(*query.Marker)
	if deleted, found := s.deletedZones[id]; found && s.now().Sub(deleted.at) <= deletedZoneAge {
		return map[string]*domain.Zone{id: &deleted.zone}
	}
	return s.zones
}
