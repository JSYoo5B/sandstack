package dns

import (
	"slices"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

const maxProjectID = 36

// ShareSortKeys are the sort keys of a share list.
var ShareSortKeys = []string{"created_at", "updated_at"}

// ShareZone gives a project access to a zone. Designate looks the project up
// with the caller's own token. Keystone lets only an administrator read
// another project, and Designate takes its refusal for a valid project.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/common/keystone.py
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py
func (s *Service) ShareZone(
	caller Caller, zoneID string, body any, projectExists func(string) bool,
) (domain.Share, error) {
	object, ok := body.(*Object)
	if !ok {
		return domain.Share{}, &Error{Kind: KindUnknown}
	}
	target := pythonString(object.values["target_project_id"])
	if slices.Contains(caller.Credentials.Roles, "admin") && !projectExists(target) {
		return domain.Share{}, &Error{
			Kind: KindInvalidProject, Message: target + " is not a valid project ID.",
		}
	}
	share := &domain.Share{}
	named := false
	err := parseMembers(object, map[string]member{
		"id":         {},
		"zone_id":    {},
		"project_id": {},
		"target_project_id": {immutable: true, set: func(value any) error {
			project, err := readText("target_project_id", value, maxProjectID)
			if err != nil {
				return err
			}
			if project == nil {
				return valueError("Field `target_project_id' cannot be None")
			}
			share.TargetProjectID, named = *project, true
			return nil
		}},
		"created_at": {},
		"updated_at": {},
	}, "shared_zone")
	if err != nil {
		return domain.Share{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	zone, err := s.visibleZone(caller, zoneID)
	if err != nil {
		return domain.Share{}, err
	}
	if err := s.check(caller, "share_zone", ownedBy(zone.ProjectID)); err != nil {
		return domain.Share{}, err
	}
	if err := requireProject(caller); err != nil {
		return domain.Share{}, err
	}
	if !named {
		// The column refuses NULL, which Designate does not translate.
		return domain.Share{}, &Error{Kind: KindUnknown}
	}
	if share.TargetProjectID == zone.ProjectID {
		return domain.Share{}, badRequest("Cannot share the zone with the zone owner.")
	}
	share.ZoneID, share.ProjectID = zone.ID, caller.projectID()
	for _, other := range s.shares {
		if other.ZoneID == share.ZoneID && other.ProjectID == share.ProjectID &&
			other.TargetProjectID == share.TargetProjectID {
			return domain.Share{}, &Error{Kind: KindDuplicateShare, Message: "Duplicate SharedZone"}
		}
	}
	share.ID, share.CreatedAt = s.newID(), s.timestamp()
	s.shares[share.ID] = share
	return *share, nil
}

// ListShares lists the shares the caller's project gave or received. A zone
// that does not exist has none.
func (s *Service) ListShares(caller Caller, zoneID string, query ListQuery) (Page[domain.Share], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(caller, "find_zone_shares", nil); err != nil {
		return Page[domain.Share]{}, err
	}
	if !caller.AllProjects {
		project := caller.projectID()
		if target, ok := query.Filters["target_project_id"]; ok {
			project = target
		}
		if err := s.check(caller, "find_project_zone_share", ownedBy(project)); err != nil {
			return Page[domain.Share]{}, err
		}
	}
	var visible []*domain.Share
	for _, share := range s.shares {
		if share.ZoneID == canonicalID(zoneID) && seesShare(caller, *share) &&
			matchesAll(share, query.Filters, shareColumn) {
			visible = append(visible, share)
		}
	}
	return copyPage(s.shares, visible, len(visible), query, shareColumn)
}

func (s *Service) GetShare(caller Caller, zoneID, shareID string) (domain.Share, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	share, err := s.readableShare(caller, zoneID, shareID)
	if err != nil {
		return domain.Share{}, err
	}
	return *share, nil
}

// readableShare needs the project that created the share. The project that
// received it can only list it.
func (s *Service) readableShare(caller Caller, zoneID, shareID string) (*domain.Share, error) {
	share, ok := s.shares[canonicalID(shareID)]
	if !ok || share.ZoneID != canonicalID(zoneID) || !seesShare(caller, *share) {
		return nil, errShareNotFound
	}
	if err := s.check(caller, "get_zone_share", ownedBy(share.ProjectID)); err != nil {
		return nil, err
	}
	return share, nil
}

// UnshareZone refuses while the other project still owns something in the
// zone.
func (s *Service) UnshareZone(caller Caller, zoneID, shareID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	share, err := s.readableShare(caller, zoneID, shareID)
	if err != nil {
		return err
	}
	if err := s.check(caller, "unshare_zone", ownedBy(share.ProjectID)); err != nil {
		return err
	}
	for _, zone := range s.zones {
		if zone.ParentID == share.ZoneID && zone.ProjectID == share.TargetProjectID {
			return &Error{
				Kind: KindShareHasSubzone,
				Message: "Please delete all subzones owned by project " + share.TargetProjectID +
					" before unsharing this zone",
			}
		}
	}
	for _, set := range s.zoneRecordSets(share.ZoneID) {
		if set.ProjectID == share.TargetProjectID {
			return &Error{
				Kind: KindShareHasRecordSets,
				Message: "Please delete all recordsets owned by project " + share.TargetProjectID +
					" before unsharing this zone.",
			}
		}
	}
	delete(s.shares, share.ID)
	return nil
}

func seesShare(caller Caller, share domain.Share) bool {
	return caller.sees(share.ProjectID) || share.TargetProjectID == caller.projectID()
}

func (s *Service) sharedWith(zoneID string, caller Caller) bool {
	for _, share := range s.shares {
		if share.ZoneID == zoneID && share.TargetProjectID == caller.projectID() {
			return true
		}
	}
	return false
}

func (s *Service) hasShares(zoneID string) bool {
	for _, share := range s.shares {
		if share.ZoneID == zoneID {
			return true
		}
	}
	return false
}

func (s *Service) removeShares(zoneID string) {
	for id, share := range s.shares {
		if share.ZoneID == zoneID {
			delete(s.shares, id)
		}
	}
}

// present copies a zone for a response.
func (s *Service) present(zone *domain.Zone) domain.Zone {
	shown := zone.Clone()
	shown.Shared = s.hasShares(zone.ID)
	return shown
}

// zoneTarget is a policy target for a zone. A share counts only when the
// caller has no other access to the zone.
func (s *Service) zoneTarget(caller Caller, zone domain.Zone) policy.Target {
	target := ownedBy(zone.ProjectID)
	target["zone_shared"] = !caller.sees(zone.ProjectID) && s.sharedWith(zone.ID, caller)
	return target
}

func shareColumn(share *domain.Share, name string) any {
	switch name {
	case "id":
		return share.ID
	case "created_at":
		return share.CreatedAt
	case "updated_at":
		return optionalTime(share.UpdatedAt)
	case "target_project_id":
		return share.TargetProjectID
	default:
		return nil
	}
}
