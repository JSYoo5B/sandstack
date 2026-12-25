package dns

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

const (
	defaultTTL    = 3600
	defaultRetry  = 600
	defaultExpire = 86400
	// managedEmail is the contact of zones that no client names one for.
	managedEmail = "hostmaster@example.com"
)

// CreateZone answers with the pending zone. Its SOA and, for a primary zone,
// NS record sets exist as soon as the zone does.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py
func (s *Service) CreateZone(caller Caller, body any) (domain.Zone, error) {
	object, err := requireObject(body)
	if err != nil {
		return domain.Zone{}, err
	}
	if _, ok := object.values["type"]; !ok {
		object.Set("type", string(domain.ZonePrimary))
	}
	zone := &domain.Zone{TTL: defaultTTL}
	changes, err := parseZone(object, zone)
	if err != nil {
		return domain.Zone{}, err
	}
	if err := validateZone(*zone, changes); err != nil {
		return domain.Zone{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	zone.Serial = s.timestamp().Unix()
	if zone.Type == domain.ZoneSecondary {
		zone.Email = managedEmail
		zone.Serial = 1
	}
	zone.Retry, zone.Expire = defaultRetry, defaultExpire
	return s.addZone(caller, zone, nil)
}

// addZone stores a new zone together with the record sets of an import. A
// refusal leaves nothing behind.
func (s *Service) addZone(caller Caller, zone *domain.Zone, sets []*domain.RecordSet) (domain.Zone, error) {
	zone.ProjectID = cmp.Or(zone.ProjectID, caller.projectID())
	if err := s.check(caller, "create_zone", ownedBy(zone.ProjectID)); err != nil {
		return domain.Zone{}, err
	}
	// Designate leaves these zones to its management command.
	// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py#L3179-L3190
	if zone.Type == domain.ZoneCatalog {
		return domain.Zone{}, &Error{
			Kind: KindForbidden, Message: "This operation is not allowed for catalog zones.",
		}
	}
	if err := requireProject(caller); err != nil {
		return domain.Zone{}, err
	}
	if err := s.checkZoneQuota(zone.ProjectID); err != nil {
		return domain.Zone{}, err
	}
	if err := s.checkZoneName(caller, zone.Name); err != nil {
		return domain.Zone{}, err
	}
	parent, subzones, err := s.placeZone(*zone)
	if err != nil {
		return domain.Zone{}, err
	}
	if !strings.Contains(zone.Email, "@") {
		// Only the contact of an imported SOA record can lack a domain.
		// Designate fails in Python when it writes the new SOA record.
		return domain.Zone{}, errors.New("substring not found")
	}
	// The managed record sets count against the quota of a new zone.
	managed := 1
	if zone.Type == domain.ZonePrimary {
		managed = 2
	}
	if err := s.checkLimit(zone.ProjectID, "zone_recordsets", managed); err != nil {
		return domain.Zone{}, err
	}
	if parent != nil {
		zone.ParentID = parent.ID
	}
	s.storeZone(zone, caller.projectID())
	for _, set := range sets {
		if err := s.addRecordSet(*zone, set, zone.ProjectID); err != nil {
			s.removeZone(zone.ID)
			return domain.Zone{}, err
		}
	}
	created := s.present(zone)

	for _, subzone := range subzones {
		subzone.ParentID = zone.ID
		subzone.Begin(domain.ActionUpdate, true)
		subzone.Touch(s.timestamp())
	}
	s.settleUnlessHeld(append(subzones, zone)...)
	return created, nil
}

// placeZone finds the zones around a new one. Zones of other projects may
// neither share its name nor lie above or below it.
func (s *Service) placeZone(zone domain.Zone) (*domain.Zone, []*domain.Zone, error) {
	var twin, parent *domain.Zone
	var subzones []*domain.Zone
	for _, other := range s.sortedZones() {
		switch {
		case sameName(other.Name, zone.Name):
			twin = other
		case other.Contains(zone.Name):
			if parent == nil || len(other.Name) > len(parent.Name) {
				parent = other
			}
		case zone.Contains(other.Name):
			subzones = append(subzones, other)
		}
	}
	if twin != nil && twin.ProjectID != zone.ProjectID {
		return nil, nil, &Error{
			Kind: KindDuplicateZone, Message: "Zone already exists, owned by a different tenant",
		}
	}
	if parent != nil && parent.ProjectID != zone.ProjectID {
		return nil, nil, &Error{
			Kind: KindIllegalChild, Message: "Unable to create subzone in another tenants zone",
		}
	}
	for _, subzone := range subzones {
		if subzone.ProjectID != zone.ProjectID {
			return nil, nil, &Error{
				Kind:    KindIllegalParent,
				Message: "Unable to create zone because another tenant owns a subzone of the zone",
			}
		}
	}
	if twin != nil {
		return nil, nil, &Error{Kind: KindDuplicateZone, Message: "Duplicate Zone"}
	}
	return parent, subzones, nil
}

// storeZone gives the managed record sets to the project of the request, which
// differs from the zone's for a reverse zone.
func (s *Service) storeZone(zone *domain.Zone, projectID string) {
	now := s.timestamp()
	zone.ID = s.newID()
	zone.PoolID = DefaultPoolID
	zone.Refresh = int64(refreshMinimum + s.random(refreshSpread))
	zone.Minimum = 3600
	zone.Version = 1
	zone.CreatedAt = now
	zone.Begin(domain.ActionCreate, false)
	s.zones[zone.ID] = zone

	servers := nameServers()
	s.storeManagedRecordSet(*zone, projectID, "SOA", zone.SOA(servers))
	if zone.Type == domain.ZonePrimary {
		hostnames := make([]string, len(servers))
		for i, server := range servers {
			hostnames[i] = server.Hostname
		}
		s.storeManagedRecordSet(*zone, projectID, "NS", hostnames...)
	}
}

func (s *Service) storeManagedRecordSet(zone domain.Zone, projectID, kind string, data ...string) {
	set := &domain.RecordSet{
		ID: s.newID(), ZoneID: zone.ID, ZoneName: zone.Name, ProjectID: projectID,
		Name: zone.Name, Type: kind, Version: 1, CreatedAt: zone.CreatedAt,
	}
	for _, value := range data {
		set.Records = append(set.Records, domain.Record{Data: value, Managed: true})
	}
	set.Begin(domain.ActionCreate)
	s.recordSets[set.ID] = set
}

func (s *Service) GetZone(caller Caller, zoneID string) (domain.Zone, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	zone, err := s.readableZone(caller, zoneID)
	if err != nil {
		return domain.Zone{}, err
	}
	return s.present(zone), nil
}

func (s *Service) ZoneNameServers(caller Caller, zoneID string) ([]domain.NameServer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	zone, err := s.visibleZone(caller, zoneID)
	if err != nil {
		return nil, err
	}
	if err := s.check(caller, "get_zone_ns_records", ownedBy(zone.ProjectID)); err != nil {
		return nil, err
	}
	return nameServers(), nil
}

// ZoneSortKeys are the sort keys of a zone list.
var ZoneSortKeys = []string{"created_at", "id", "updated_at", "name", "tenant_id", "serial", "ttl", "status"}

// ListZones includes the zones shared with the caller's project, but counts
// only the project's own, as Designate does. It ignores a type filter unless
// the caller is an administrator. Designate replaces it with the one that
// hides catalog zones.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py#L1034-L1049
func (s *Service) ListZones(caller Caller, query ListQuery) (Page[domain.Zone], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(caller, "find_zones", ownedBy(caller.projectID())); err != nil {
		return Page[domain.Zone]{}, err
	}
	if !slices.Contains(caller.Credentials.Roles, "admin") {
		query.Filters = maps.Clone(query.Filters)
		delete(query.Filters, "type")
	}
	var visible []*domain.Zone
	var page Page[domain.Zone]
	for _, zone := range s.zones {
		if !matchesAll(zone, query.Filters, zoneColumn) {
			continue
		}
		if caller.sees(zone.ProjectID) {
			page.Total++
			visible = append(visible, zone)
		} else if s.sharedWith(zone.ID, caller) {
			visible = append(visible, zone)
		}
	}
	zones, err := paginate(s.zones, visible, query, zoneColumn)
	for _, zone := range zones {
		page.Items = append(page.Items, s.present(zone))
	}
	return page, err
}

func zoneColumn(zone *domain.Zone, name string) any {
	switch name {
	case "id":
		return zone.ID
	case "created_at":
		return zone.CreatedAt
	case "updated_at":
		return optionalTime(zone.UpdatedAt)
	case "name":
		return zone.Name
	case "tenant_id":
		return zone.ProjectID
	case "serial":
		return zone.Serial
	case "ttl":
		return zone.TTL
	case "status":
		return string(zone.Status)
	case "type":
		return string(zone.Type)
	case "email":
		return zone.Email
	case "pool_id":
		return zone.PoolID
	case "description":
		return optionalText(zone.Description)
	default:
		return nil
	}
}

// UpdateZone leaves the zone's status alone when only its description
// changes, because name servers never see that. A share lets an administrator
// pass the policy, but Designate then writes only the zones of the caller's
// own project.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/storage/sqlalchemy/base.py#L493-L523
func (s *Service) UpdateZone(caller Caller, zoneID string, body any) (domain.Zone, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.readableZone(caller, zoneID)
	if err != nil {
		return domain.Zone{}, err
	}
	if stored.Deleting() {
		return domain.Zone{}, errDeletingZone
	}
	object, err := requireObject(body)
	if err != nil {
		return domain.Zone{}, err
	}
	zone := s.present(stored)
	changes, err := parseZone(object, &zone)
	if err != nil {
		return domain.Zone{}, err
	}
	if err := validateZone(zone, changes); err != nil {
		return domain.Zone{}, err
	}
	if err := s.check(caller, "update_zone", ownedBy(zone.ProjectID)); err != nil {
		return domain.Zone{}, err
	}
	if !caller.sees(zone.ProjectID) {
		return domain.Zone{}, ErrZoneNotFound
	}
	if zone.PoolID == unstorablePool {
		return domain.Zone{}, &Error{Kind: KindUnknown}
	}
	if changes["attributes"] {
		zone.TransferredAt = nil
	}
	moveSerial := zone.Type == domain.ZonePrimary && changes.reachNameServers()
	pending := zone.Type == domain.ZoneSecondary || moveSerial
	if pending {
		zone.Begin(domain.ActionUpdate, moveSerial)
	}
	if pending || len(changes) > 0 {
		zone.Touch(s.timestamp())
	}
	*stored = zone
	updated := zone.Clone()
	if pending {
		s.settleUnlessHeld(stored)
	}
	return updated, nil
}

// DeleteZone answers with the zone as pending deletion. The zone stays
// readable until the change is applied.
func (s *Service) DeleteZone(caller Caller, zoneID string) (domain.Zone, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	zone, err := s.visibleZone(caller, zoneID)
	if err != nil {
		return domain.Zone{}, err
	}
	shared := s.hasShares(zone.ID)
	if err := s.prepareRemoval(caller, zone, "delete_zone"); err != nil {
		return domain.Zone{}, err
	}
	zone.Begin(domain.ActionDelete, false)
	zone.Touch(s.timestamp())
	deleted := zone.Clone()
	deleted.Shared = shared
	s.settleUnlessHeld(zone)
	return deleted, nil
}

// prepareRemoval refuses to remove a zone that still has shares or subzones,
// or takes the shares along when the caller asks for it.
func (s *Service) prepareRemoval(caller Caller, zone *domain.Zone, action string) error {
	if err := s.check(caller, action, ownedBy(zone.ProjectID)); err != nil {
		return err
	}
	if s.hasShares(zone.ID) && !caller.DeleteShares {
		return &Error{
			Kind: KindZoneShared,
			Message: "This zone is shared with other projects, please remove these shares before deletion " +
				"or use the delete-shares modifier to override this warning.",
		}
	}
	for _, other := range s.zones {
		if other.ParentID == zone.ID {
			return &Error{
				Kind:    KindZoneHasSubzone,
				Message: "Please delete any subzones before deleting this zone",
			}
		}
	}
	s.removeShares(zone.ID)
	if !caller.sees(zone.ProjectID) {
		// Designate removes the shares before the refused write.
		return ErrZoneNotFound
	}
	return nil
}

// visibleZone hides other projects' zones as if they did not exist, unless
// they are shared with the caller's project.
func (s *Service) visibleZone(caller Caller, zoneID string) (*domain.Zone, error) {
	zone, ok := s.zones[canonicalID(zoneID)]
	if !ok || !caller.sees(zone.ProjectID) && !s.sharedWith(zone.ID, caller) {
		return nil, ErrZoneNotFound
	}
	return zone, nil
}

func (s *Service) readableZone(caller Caller, zoneID string) (*domain.Zone, error) {
	zone, err := s.visibleZone(caller, zoneID)
	if err != nil {
		return nil, err
	}
	target := s.zoneTarget(caller, *zone)
	if err := s.check(caller, "get_zone", target); err != nil {
		return nil, err
	}
	return zone, nil
}
