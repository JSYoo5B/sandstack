package dns

import (
	"cmp"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

// managedProjectID owns the reverse zones Designate creates by itself.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/conf/central.py
const managedProjectID = "00000000-0000-0000-0000-000000000000"

// Networking is what the service reads from the Networking service.
type Networking interface {
	// Region is the only region with a Networking endpoint.
	Region() string
	FloatingIPs(projectID string) []domain.FloatingIP
	AllFloatingIPs() []domain.FloatingIP
}

var floatingIPKey = regexp.MustCompile(
	`^([A-Za-z0-9.\-_]{1,100}):([0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12})$`)

func parseFloatingIPKey(key string) (region, id string, err error) {
	match := floatingIPKey.FindStringSubmatch(key)
	if match == nil {
		return "", "", badRequest("Floating IP " + key + " is not in the format of <region>:<uuid>")
	}
	return match[1], match[2], nil
}

func unknownFloatingIP(region, id string, caller Caller) error {
	return &Error{Kind: KindNotFound, Message: "FloatingIP " + id + " in " + region +
		` is not associated for project "` + cmp.Or(caller.projectID(), "None") + `"`}
}

// ListFloatingIPs lists the floating IPs that have a PTR record. It reads the
// records alone, so a released floating IP stays until its record goes.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py#L1957-L2014
func (s *Service) ListFloatingIPs(caller Caller) ([]domain.FloatingIPName, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(caller, "find_records", ownedBy(caller.projectID())); err != nil {
		return nil, err
	}
	var names []domain.FloatingIPName
	for _, found := range s.pointers(func(owner domain.FloatingIPOwner) bool { return caller.sees(owner.ProjectID) }) {
		names = append(names, s.describe(found))
	}
	return names, nil
}

func (s *Service) GetFloatingIP(caller Caller, key string) (domain.FloatingIPName, error) {
	region, id, err := parseFloatingIPKey(key)
	if err != nil {
		return domain.FloatingIPName{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(caller, "find_records", ownedBy(caller.projectID())); err != nil {
		return domain.FloatingIPName{}, err
	}
	found := s.pointers(func(owner domain.FloatingIPOwner) bool {
		return caller.sees(owner.ProjectID) && owner.ID == canonicalID(id) && owner.Region == region
	})
	if len(found) == 0 {
		return domain.FloatingIPName{}, unknownFloatingIP(region, id, caller)
	}
	return s.describe(found[0]), nil
}

// UpdateFloatingIP sets the PTR record of a floating IP, or removes it when
// ptrdname is null. It returns nil when it set nothing.
func (s *Service) UpdateFloatingIP(caller Caller, key string, body any) (*domain.FloatingIPName, error) {
	region, id, err := parseFloatingIPKey(key)
	if err != nil {
		return nil, err
	}
	object, err := requireObject(body)
	if err != nil {
		return nil, err
	}
	var name, description *string
	var ttl *int64
	err = parseMembers(object, map[string]member{
		// Designate compares the body with an empty floating IP, whose key is
		// this text.
		"id": {current: "None:None"},
		"description": {writable: true, set: func(value any) (err error) {
			description, err = readText("description", value, maxDescription)
			return err
		}},
		"address": {},
		"ptrdname": {writable: true, set: func(value any) (err error) {
			if name, err = readText("ptrdname", value, 0); err != nil || name == nil {
				return err
			}
			return checkDomain(*name)
		}},
		"ttl": {writable: true, set: func(value any) (err error) {
			ttl, err = readInteger("ttl", value, 0, maxInteger)
			return err
		}},
		"action": {},
		"status": {},
	}, "floatingip")
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(caller, "set_floatingip_reverse", ownedBy(caller.projectID())); err != nil {
		return nil, err
	}
	if name == nil {
		if _, stated := object.Get("ptrdname"); !stated {
			return nil, nil
		}
		return nil, s.unsetPointer(caller, region, id)
	}
	if region != s.networking.Region() {
		return nil, &Error{Kind: KindNoEndpoint}
	}
	floatingIPs := s.networking.FloatingIPs(caller.projectID())
	at := slices.IndexFunc(floatingIPs, func(owned domain.FloatingIP) bool { return owned.ID == id })
	if at < 0 {
		return nil, unknownFloatingIP(region, id, caller)
	}
	record := domain.Record{Data: *name, Managed: true, FloatingIP: &domain.FloatingIPOwner{
		FloatingIP: floatingIPs[at], ProjectID: caller.projectID(), Description: description,
		CreatedAt: s.timestamp(),
	}}
	return s.storePointer(caller, record, ttl)
}

// storePointer replaces the PTR record of an address, whichever project's
// floating IP had it before.
func (s *Service) storePointer(
	caller Caller, record domain.Record, ttl *int64,
) (*domain.FloatingIPName, error) {
	zoneName, name, err := reverseNames(record.FloatingIP.Address)
	if err != nil {
		return nil, err
	}
	zone, err := s.reverseZone(caller, zoneName)
	if err != nil {
		return nil, err
	}
	if zone.Deleting() {
		return nil, errDeletingZone
	}
	sets := s.zoneRecordSets(zone.ID)
	at := slices.IndexFunc(sets, func(set *domain.RecordSet) bool {
		return set.Type == "PTR" && sameName(set.Name, name)
	})
	var set *domain.RecordSet
	if at < 0 {
		set = &domain.RecordSet{Name: name, Type: "PTR", TTL: ttl, Records: []domain.Record{record}}
		if err := s.addRecordSet(*zone, set, caller.projectID()); err != nil {
			return nil, err
		}
	} else {
		set = sets[at]
		if err := s.checkPlacement(*zone, *set); err != nil {
			return nil, err
		}
		set.TTL, set.Records = ttl, []domain.Record{record}
		set.Begin(domain.ActionUpdate)
		set.Touch(s.timestamp())
	}
	shown := s.describe(pointer{set: set, record: set.Records[0]})
	s.moveZone(zone)
	return &shown, nil
}

// reverseNames gives the reverse zone of an IPv4 address, which covers its
// first three octets, and the name of its PTR record.
func reverseNames(address string) (zone, name string, err error) {
	parsed, err := netip.ParseAddr(address)
	if err != nil || !parsed.Is4() {
		return "", "", &Error{Kind: KindUnknown}
	}
	octets := parsed.As4()
	labels := make([]string, len(octets))
	for i, octet := range octets {
		labels[len(octets)-1-i] = strconv.Itoa(int(octet))
	}
	zone = strings.Join(labels[1:], ".") + ".in-addr.arpa."
	return zone, labels[0] + "." + zone, nil
}

// reverseZone finds or creates the zone that Designate manages. A zone that
// a project has at that name, above it, or below it gets in the way.
func (s *Service) reverseZone(caller Caller, name string) (*domain.Zone, error) {
	for _, zone := range s.zones {
		if zone.ProjectID == managedProjectID && sameName(zone.Name, name) {
			return zone, nil
		}
	}
	created, err := s.addZone(caller.elevated(), &domain.Zone{
		ProjectID: managedProjectID, Name: name, Email: managedEmail, Type: domain.ZonePrimary, TTL: defaultTTL,
		Serial: s.timestamp().Unix(), Retry: defaultRetry, Expire: defaultExpire,
	}, nil)
	if err != nil {
		return nil, err
	}
	return s.zones[created.ID], nil
}

// unsetPointer looks only at the records, so it also works for a floating IP
// that no longer exists. Designate does not compare the region.
func (s *Service) unsetPointer(caller Caller, region, id string) error {
	found := s.pointers(func(owner domain.FloatingIPOwner) bool {
		return owner.ID == canonicalID(id) && owner.ProjectID == caller.projectID()
	})
	if len(found) == 0 {
		return &Error{Kind: KindNotFound, Message: "No such FloatingIP " + region + ":" + id}
	}
	return s.removePointer(found[0])
}

func (s *Service) removePointer(found pointer) error {
	zone, set := s.zones[found.set.ZoneID], found.set
	if zone.Deleting() {
		return errDeletingZone
	}
	if len(set.Records) == 1 {
		delete(s.recordSets, set.ID)
	} else {
		set.Records = slices.DeleteFunc(slices.Clone(set.Records), func(record domain.Record) bool {
			return record.FloatingIP == found.record.FloatingIP
		})
		set.Begin(domain.ActionUpdate)
		set.Touch(s.timestamp())
	}
	s.moveZone(zone)
	return nil
}

// RemoveStalePointers runs once the producer task that removes the PTR
// records of released floating IPs. The task does nothing while no floating
// IP exists at all, because it takes that for a failed request.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/producer/tasks.py#L423-L570
func (s *Service) RemoveStalePointers() {
	s.mu.Lock()
	defer s.mu.Unlock()
	existing := make(map[string]bool)
	for _, floatingIP := range s.networking.AllFloatingIPs() {
		existing[floatingIP.ID] = true
	}
	if len(existing) == 0 {
		return
	}
	for _, stale := range s.pointers(func(owner domain.FloatingIPOwner) bool { return !existing[owner.ID] }) {
		// The task leaves a record it cannot remove for its next run.
		_ = s.removePointer(stale)
	}
}

// pointer is a record of a floating IP with the record set that holds it.
type pointer struct {
	set    *domain.RecordSet
	record domain.Record
}

func (s *Service) pointers(wanted func(domain.FloatingIPOwner) bool) []pointer {
	var found []pointer
	for _, set := range s.recordSets {
		for _, record := range set.Records {
			if record.FloatingIP != nil && wanted(*record.FloatingIP) {
				found = append(found, pointer{set: set, record: record})
			}
		}
	}
	slices.SortFunc(found, func(a, b pointer) int {
		first, second := a.record.FloatingIP, b.record.FloatingIP
		return cmp.Or(first.CreatedAt.Compare(second.CreatedAt), cmp.Compare(first.Address, second.Address))
	})
	return found
}

// describe shows the status of the record set and falls back to the zone's
// TTL.
func (s *Service) describe(found pointer) domain.FloatingIPName {
	ttl := s.zones[found.set.ZoneID].TTL
	if found.set.TTL != nil {
		ttl = *found.set.TTL
	}
	owner := found.record.FloatingIP
	return domain.FloatingIPName{
		FloatingIP: owner.FloatingIP, Name: found.record.Data, Description: owner.Description, TTL: ttl,
		Status: found.set.Status(), Action: found.set.Action(),
	}
}
