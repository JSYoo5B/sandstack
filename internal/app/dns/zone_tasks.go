package dns

import (
	"encoding/json"

	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

// AbandonZone forgets a zone at once and tells no name server.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py#L1124-L1184
func (s *Service) AbandonZone(caller Caller, zoneID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	zone, err := s.visibleZone(caller, zoneID)
	if err != nil {
		return err
	}
	if err := s.prepareRemoval(caller, zone, "abandon_zone"); err != nil {
		return err
	}
	s.removeZone(zone.ID)
	return nil
}

// TransferZone accepts the request to refresh a secondary zone and leaves the
// zone alone. Designate does the same when no master answers its query.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py#L1214-L1244
func (s *Service) TransferZone(caller Caller, zoneID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	zone, err := s.readableZone(caller, zoneID)
	if err != nil {
		return err
	}
	if err := s.check(caller, "xfr_zone", ownedBy(zone.ProjectID)); err != nil {
		return err
	}
	if zone.Type != domain.ZoneSecondary {
		return badRequest("Can't XFR a non Secondary zone.")
	}
	return nil
}

// MoveZone always refuses, because the only pool already has the zone.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/api/v2/controllers/zones/tasks/pool_move.py
func (s *Service) MoveZone(caller Caller, zoneID string, body any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.readableZone(caller, zoneID)
	if err != nil {
		return err
	}
	if stored.Deleting() {
		return badRequest("Can not move a deleting zone")
	}
	switch body.(type) {
	case json.Number, bool:
		// Designate looks for pool_id in the body before it reads the body's
		// type, which Python refuses.
		return &Error{Kind: KindUnknown}
	}
	object, err := requireObject(body)
	if err != nil {
		return err
	}
	pool, _ := object.Get("pool_id")
	if text, ok := pool.(string); ok && canonicalID(text) == stored.PoolID {
		return badRequest("Target pool must be different for zone pool move")
	}
	if pool == nil {
		object.take("pool_id")
	}
	zone := s.present(stored)
	changes, err := parseZone(object, &zone)
	if err != nil {
		return err
	}
	if err := validateZone(zone, changes); err != nil {
		return err
	}
	if err := s.check(caller, "pool_move_zone", ownedBy(caller.projectID())); err != nil {
		return err
	}
	if pool == nil {
		return badRequest("No valid pool selected")
	}
	if zone.PoolID == unstorablePool {
		return &Error{Kind: KindUnknown}
	}
	return badRequest("Target pool does not exist")
}
