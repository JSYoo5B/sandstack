package dns

import (
	"slices"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

// CreateRecordSet adds records to a zone and moves the zone's serial. A
// record set without records changes nothing the name servers serve.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py
func (s *Service) CreateRecordSet(caller Caller, zoneID string, body any) (domain.RecordSet, error) {
	object, err := requireObject(body)
	if err != nil {
		return domain.RecordSet{}, err
	}
	draft, err := parseRecordSet(object, domain.RecordSet{})
	if err != nil {
		return domain.RecordSet{}, err
	}
	if err := draft.validate(); err != nil {
		return domain.RecordSet{}, err
	}
	switch draft.Type {
	case "SOA":
		return domain.RecordSet{}, badRequest("Creating a SOA recordset is not allowed")
	case "TLSA":
		if err := checkTLSAName(draft.Name); err != nil {
			return domain.RecordSet{}, err
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	zone, err := s.visibleZone(caller, zoneID)
	if err != nil {
		return domain.RecordSet{}, err
	}
	if zone.Deleting() {
		return domain.RecordSet{}, errDeletingZone
	}
	set := &draft.RecordSet
	if err := s.check(caller, "create_recordset", s.recordSetTarget(caller, *zone, *set)); err != nil {
		return domain.RecordSet{}, err
	}
	// The record set belongs to the caller, who may not own the zone.
	// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/storage/sqlalchemy/__init__.py#L985-L994
	if err := s.addRecordSet(*zone, set, caller.projectID()); err != nil {
		return domain.RecordSet{}, err
	}
	created := set.Clone()
	if len(set.Records) > 0 {
		s.moveZone(zone)
	}
	return created, nil
}

func (s *Service) addRecordSet(zone domain.Zone, set *domain.RecordSet, projectID string) error {
	set.ZoneID, set.ZoneName, set.ProjectID = zone.ID, zone.Name, projectID
	if err := s.checkRecordSetQuota(zone); err != nil {
		return err
	}
	if err := s.checkPlacement(zone, *set); err != nil {
		return err
	}
	if err := s.checkRecordQuota(zone, *set); err != nil {
		return err
	}
	for _, other := range s.zoneRecordSets(zone.ID) {
		if sameName(other.Name, set.Name) && other.Type == set.Type {
			return &Error{Kind: KindDuplicateRecordSet, Message: "Duplicate RecordSet"}
		}
	}
	set.ID, set.Version, set.CreatedAt = s.newID(), 1, s.timestamp()
	set.Begin(domain.ActionCreate)
	s.recordSets[set.ID] = set
	return nil
}

// moveZone records that the zone's records changed.
func (s *Service) moveZone(zone *domain.Zone) {
	zone.Begin(domain.ActionUpdate, true)
	zone.Touch(s.timestamp())
	s.settleUnlessHeld(zone)
}

func (s *Service) recordSetTarget(caller Caller, zone domain.Zone, set domain.RecordSet) policy.Target {
	target := s.zoneTarget(caller, zone)
	target["zone_type"] = string(zone.Type)
	target["recordset_project_id"] = set.ProjectID
	return target
}

// checkPlacement refuses names outside the zone, names that belong to a
// child zone, and CNAME records next to others.
func (s *Service) checkPlacement(zone domain.Zone, set domain.RecordSet) error {
	misplaced := func(message string) error {
		return &Error{Kind: KindInvalidRecordSetLocation, Message: message}
	}
	if set.Name == "" {
		return invalidObject()
	}
	if len(set.Name) > 255 {
		return &Error{Kind: KindInvalidRecordSetName, Message: "Name too long"}
	}
	if !containsExactly(zone.Name, set.Name) {
		return misplaced("RecordSet is not contained within it's parent zone")
	}
	if set.Type == "CNAME" && set.Name == zone.Name {
		return misplaced("CNAME recordsets may not be created at the zone apex")
	}
	for _, other := range s.zoneRecordSets(zone.ID) {
		if other.ID != set.ID && sameName(other.Name, set.Name) &&
			(set.Type == "CNAME" || other.Type == "CNAME") {
			return misplaced("CNAME recordsets may not share a name with any other records")
		}
	}
	if set.Name != zone.Name {
		for _, child := range s.sortedZones() {
			if child.ParentID == zone.ID && containsExactly(child.Name, set.Name) {
				return misplaced("RecordSet belongs in a child zone: " + child.Name)
			}
		}
	}
	if set.Type == "CNAME" && len(set.Records) > 1 {
		return badRequest("CNAME recordsets may not have more than 1 record")
	}
	return nil
}

// containsExactly compares in Python, so case matters here.
func containsExactly(zoneName, name string) bool {
	return name == zoneName || strings.HasSuffix(name, "."+zoneName)
}

func (s *Service) GetRecordSet(caller Caller, zoneID, recordSetID string) (domain.RecordSet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, set, err := s.readableRecordSet(caller, zoneID, recordSetID)
	if err != nil {
		return domain.RecordSet{}, err
	}
	return set.Clone(), nil
}

// FindRecordSet looks a record set up in any zone.
func (s *Service) FindRecordSet(caller Caller, recordSetID string) (domain.RecordSet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	found, ok := s.recordSets[canonicalID(recordSetID)]
	if !ok {
		return domain.RecordSet{}, errRecordSetNotFound
	}
	_, set, err := s.readableRecordSet(caller, found.ZoneID, recordSetID)
	if err != nil {
		return domain.RecordSet{}, err
	}
	return set.Clone(), nil
}

func (s *Service) readableRecordSet(
	caller Caller, zoneID, recordSetID string,
) (*domain.Zone, *domain.RecordSet, error) {
	set, ok := s.recordSets[canonicalID(recordSetID)]
	if !ok || set.ZoneID != canonicalID(zoneID) {
		return nil, nil, errRecordSetNotFound
	}
	zone, err := s.visibleZone(caller, zoneID)
	if err != nil {
		return nil, nil, err
	}
	if err := s.check(caller, "get_recordset", s.zoneTarget(caller, *zone)); err != nil {
		return nil, nil, err
	}
	return zone, set, nil
}

var (
	// RecordSetSortKeys are the sort keys of a record set list over all zones.
	RecordSetSortKeys = []string{"created_at", "updated_at", "zone_id", "tenant_id", "name", "type", "ttl"}
	// ZoneRecordSetSortKeys are the sort keys within one zone.
	ZoneRecordSetSortKeys = []string{
		"created_at", "id", "updated_at", "zone_id", "tenant_id", "name", "type", "ttl", "records",
	}
)

// ListRecordSets lists one zone, or every zone when zoneID is empty. The
// zone's owner and the projects that share it see every record set in it.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py#L1654-L1684
func (s *Service) ListRecordSets(caller Caller, zoneID string, query ListQuery) (Page[domain.RecordSet], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	wholeZone := false
	if zoneID != "" {
		zone, err := s.readableZone(caller, zoneID)
		if err != nil {
			return Page[domain.RecordSet]{}, err
		}
		zoneID = zone.ID
		wholeZone = zone.ProjectID == caller.projectID() || s.sharedWith(zone.ID, caller)
	}
	if err := s.check(caller, "find_recordsets", ownedBy(caller.projectID())); err != nil {
		return Page[domain.RecordSet]{}, err
	}
	columns := make(map[string]string)
	for name, filter := range query.Filters {
		if name != "data" && name != "status" {
			columns[name] = filter
		}
	}
	var visible []*domain.RecordSet
	for _, set := range s.recordSets {
		if (zoneID == "" || set.ZoneID == zoneID) && (wholeZone || caller.sees(set.ProjectID)) &&
			matchesAll(set, columns, recordSetColumn) && matchesRecord(*set, query.Filters) {
			visible = append(visible, set)
		}
	}
	page := Page[domain.RecordSet]{Total: len(visible)}
	sets, err := paginate(s.recordSets, visible, query, recordSetColumn)
	if len(sets) == 0 {
		// Designate does not count behind an empty page.
		// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/storage/sqlalchemy/base.py#L392-L399
		page.Total = 0
	}
	for _, set := range sets {
		page.Items = append(page.Items, set.Clone())
	}
	return page, err
}

// matchesRecord applies the data and status filters, which one record has to
// satisfy together.
func matchesRecord(set domain.RecordSet, filters map[string]string) bool {
	data, byData := filters["data"]
	status, byStatus := filters["status"]
	if !byData && !byStatus {
		return true
	}
	return slices.ContainsFunc(set.Records, func(record domain.Record) bool {
		return (!byData || matches(record.Data, data)) && (!byStatus || matches(string(record.Status), status))
	})
}

func recordSetColumn(set *domain.RecordSet, name string) any {
	switch name {
	case "id":
		return set.ID
	case "created_at":
		return set.CreatedAt
	case "updated_at":
		return optionalTime(set.UpdatedAt)
	case "zone_id":
		return set.ZoneID
	case "tenant_id":
		return set.ProjectID
	case "name":
		return set.Name
	case "type":
		return set.Type
	case "ttl":
		if set.TTL == nil {
			return nil
		}
		return *set.TTL
	case "description":
		return optionalText(set.Description)
	default:
		return nil
	}
}

// UpdateRecordSet marks every record as updated, even when the body repeats
// the stored values.
func (s *Service) UpdateRecordSet(
	caller Caller, zoneID, recordSetID string, body any,
) (domain.RecordSet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	zone, stored, err := s.readableRecordSet(caller, zoneID, recordSetID)
	if err != nil {
		return domain.RecordSet{}, err
	}
	switch {
	case stored.Managed() && !caller.EditManagedRecords:
		return domain.RecordSet{}, badRequest("Managed records may not be updated")
	case stored.Type == "SOA":
		return domain.RecordSet{}, badRequest("Updating SOA recordsets is not allowed")
	case stored.Type == "NS" && stored.Name == zone.Name:
		return domain.RecordSet{}, badRequest("Updating a root zone NS record is not allowed")
	}
	object, err := requireObject(body)
	if err != nil {
		return domain.RecordSet{}, err
	}
	draft, err := parseRecordSet(object, *stored)
	if err != nil {
		return domain.RecordSet{}, err
	}
	if err := draft.validate(); err != nil {
		return domain.RecordSet{}, err
	}
	if zone.Deleting() {
		return domain.RecordSet{}, errDeletingZone
	}
	set := draft.RecordSet
	if err := s.check(caller, "update_recordset", s.recordSetTarget(caller, *zone, *stored)); err != nil {
		return domain.RecordSet{}, err
	}
	if err := s.checkPlacement(*zone, set); err != nil {
		return domain.RecordSet{}, err
	}
	if err := s.checkRecordQuota(*zone, set); err != nil {
		return domain.RecordSet{}, err
	}
	set.Begin(domain.ActionUpdate)
	set.Touch(s.timestamp())
	*stored = set
	updated := set.Clone()
	s.moveZone(zone)
	return updated, nil
}

// DeleteRecordSet removes the record set at once. Only the zone keeps the
// change pending.
func (s *Service) DeleteRecordSet(caller Caller, zoneID, recordSetID string) (domain.RecordSet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	zone, set, err := s.readableRecordSet(caller, zoneID, recordSetID)
	if err != nil {
		return domain.RecordSet{}, err
	}
	if set.Type == "SOA" {
		return domain.RecordSet{}, badRequest("Deleting a SOA recordset is not allowed")
	}
	if zone.Deleting() {
		return domain.RecordSet{}, errDeletingZone
	}
	if err := s.check(caller, "delete_recordset", s.recordSetTarget(caller, *zone, *set)); err != nil {
		return domain.RecordSet{}, err
	}
	if set.Managed() && !caller.EditManagedRecords {
		return domain.RecordSet{}, badRequest("Managed records may not be deleted")
	}
	deleted := set.Clone()
	deleted.Begin(domain.ActionDelete)
	deleted.Touch(s.timestamp())
	delete(s.recordSets, set.ID)
	s.moveZone(zone)
	return deleted, nil
}
