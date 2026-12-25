package dns

import domain "github.com/JSYoo5B/sandstack/internal/domain/dns"

// SetHoldChanges keeps later zone changes pending until a test finishes them.
// Changes that are already pending stay pending when holding stops.
func (s *Service) SetHoldChanges(hold bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holdChanges = hold
}

// CompleteChange applies a zone's pending or failed change as if its name
// servers had answered with the new serial.
func (s *Service) CompleteChange(zoneID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	zone, ok := s.zones[canonicalID(zoneID)]
	if !ok {
		return ErrZoneNotFound
	}
	if zone.Status == domain.StatusActive {
		return ErrNoPendingChange
	}
	s.settle(zone, true)
	return nil
}

// FailChange turns a pending create or update into an error. Designate
// removes a deleted zone whatever the worker reports, so a pending delete
// cannot fail.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py
func (s *Service) FailChange(zoneID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	zone, ok := s.zones[canonicalID(zoneID)]
	if !ok {
		return ErrZoneNotFound
	}
	if zone.Status != domain.StatusPending || zone.Deleting() {
		return ErrNoPendingChange
	}
	s.settle(zone, false)
	return nil
}

// settleUnlessHeld stands in for Designate's producer and worker. A change
// takes effect right after the response that reports it as pending.
func (s *Service) settleUnlessHeld(zones ...*domain.Zone) {
	if s.holdChanges {
		return
	}
	for _, zone := range zones {
		if zone.Status == domain.StatusPending {
			s.settle(zone, true)
		}
	}
}

func (s *Service) settle(zone *domain.Zone, succeeded bool) {
	if zone.Deleting() {
		s.removeZone(zone.ID)
		return
	}
	now := s.timestamp()
	sets := s.zoneRecordSets(zone.ID)
	if zone.SerialPending {
		zone.SerialPending = false
		zone.Serial = now.Unix()
		for _, set := range sets {
			if set.Type == "SOA" && zone.Type == domain.ZonePrimary {
				set.Records[0].Data = zone.SOA(nameServers())
				set.Touch(now)
			}
		}
	}
	zone.Finish(succeeded)
	zone.Touch(now)
	for _, set := range sets {
		set.Finish(succeeded)
	}
}

func (s *Service) removeZone(zoneID string) {
	s.keepDeletedZone(zoneID)
	delete(s.zones, zoneID)
	s.removeShares(zoneID)
	for _, set := range s.zoneRecordSets(zoneID) {
		delete(s.recordSets, set.ID)
	}
}
