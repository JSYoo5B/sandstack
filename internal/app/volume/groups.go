package volume

import (
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

// NewGroup is a generic group create request with its group type resolved to an ID.
type NewGroup struct {
	ProjectID        string
	UserID           string
	Name             domain.NullableText
	Description      domain.NullableText
	GroupTypeID      string
	VolumeTypes      []string
	AvailabilityZone *string
	Admin            bool
}

// GroupUpdate holds the fields of an update request. The volume lists are
// comma-separated and empty when absent.
type GroupUpdate struct {
	Name          *string
	Description   *string
	AddVolumes    string
	RemoveVolumes string
	Admin         bool
}

// CreateGroup stores a group. The reference backend serves ordinary groups with
// Cinder's generic implementation, so a placed group is available at once.
func (s *Service) CreateGroup(request NewGroup) (domain.Group, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	typeIDs, err := s.groupVolumeTypeIDs(request.VolumeTypes)
	if err != nil {
		return domain.Group{}, err
	}
	if index := s.groupTypeIndexLocked(request.GroupTypeID); index < 0 || !request.Admin && !s.groupTypes[index].Public {
		return domain.Group{}, GroupTypeNotFoundError{Selector: request.GroupTypeID}
	}
	zone, err := groupZone(request.AvailabilityZone)
	if err != nil {
		return domain.Group{}, err
	}
	if err := s.checkGroupQuotaLocked(request.ProjectID); err != nil {
		return domain.Group{}, err
	}
	group := domain.Group{
		ID: s.newID(), ProjectID: request.ProjectID, UserID: request.UserID,
		Name: request.Name, Description: request.Description, GroupTypeID: request.GroupTypeID,
		State: domain.StateError, AvailabilityZone: zone, VolumeTypeIDs: typeIDs,
		CreatedAt: s.now().UTC(), Scheduled: s.groupSchedulableLocked(typeIDs),
	}
	if group.Scheduled {
		group.State = domain.StateAvailable
	}
	s.groups = append(s.groups, group)
	return cloneGroup(group), nil
}

func (s *Service) groupVolumeTypeIDs(selectors []string) ([]string, error) {
	typeIDs := make([]string, 0, len(selectors))
	for _, selector := range selectors {
		volumeType, ok := s.findVolumeType(selector)
		if !ok {
			return nil, VolumeTypeNotFoundError{Selector: selector, ByName: !uuids.IsLike(selector)}
		}
		if !slices.Contains(typeIDs, volumeType.ID) {
			typeIDs = append(typeIDs, volumeType.ID)
		}
	}
	return typeIDs, nil
}

func groupZone(requested *string) (string, error) {
	if requested == nil || *requested == StandardAvailabilityZone {
		return StandardAvailabilityZone, nil
	}
	return "", GroupRefusalError{
		Message: "Invalid input received: Availability zone '" + *requested + "' is invalid."}
}

func (s *Service) groupSchedulableLocked(typeIDs []string) bool {
	schedulable := s.volumeBackendActive()
	for _, typeID := range typeIDs {
		schedulable = schedulable && s.scheduleFailureLocked(typeID, 0) == ""
	}
	return schedulable
}

// Group returns a group of any project.
func (s *Service) Group(id string) (domain.Group, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	index := s.groupIndexLocked(id)
	if index < 0 {
		return domain.Group{}, false
	}
	return cloneGroup(s.groups[index]), true
}

// Groups returns the project's groups, or every group with allProjects.
func (s *Service) Groups(projectID string, allProjects bool) []domain.Group {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var groups []domain.Group
	for _, group := range s.groups {
		if allProjects || group.ProjectID == projectID {
			groups = append(groups, cloneGroup(group))
		}
	}
	return groups
}

// GroupVolumeIDs lists the volumes of a group, oldest first.
func (s *Service) GroupVolumeIDs(groupID string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := []string{}
	for _, volume := range s.groupVolumesLocked(groupID) {
		ids = append(ids, volume.ID)
	}
	return ids
}

func (s *Service) groupVolumesLocked(groupID string) []domain.Volume {
	var volumes []domain.Volume
	for _, volume := range s.volumes {
		if volume.GroupID == groupID {
			volumes = append(volumes, volume)
		}
	}
	slices.SortFunc(volumes, func(a, b domain.Volume) int {
		if order := a.CreatedAt.Compare(b.CreatedAt); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return volumes
}

// DeleteGroup removes a group, and its volumes when deleteVolumes is set. The
// reference driver cannot delete a scheduled consistency group, which is left in
// error with its volumes.
func (s *Service) DeleteGroup(id string, deleteVolumes bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.groupIndexLocked(id)
	if index < 0 {
		return ErrGroupNotFound
	}
	group := &s.groups[index]
	switch {
	case !group.Scheduled:
		s.groups = slices.Delete(s.groups, index, index+1)
		return nil
	case s.serviceStates[VolumeServiceTopic].frozen:
		return GroupRefusalError{Message: frozenBackendMessage}
	case !deleteVolumes && group.State != domain.StateAvailable && group.State != domain.StateError:
		return GroupRefusalError{Message: "Invalid Group: Group status must be available or error, " +
			"but current status is: " + string(group.State)}
	}
	if s.groupHasSnapshotsLocked(id) {
		return GroupRefusalError{Message: "Invalid Group: Group has existing snapshots."}
	}
	volumes := s.groupVolumesLocked(id)
	copying := slices.ContainsFunc(s.groups, func(other domain.Group) bool {
		return other.SourceGroupID == id && other.State == stateCreating
	})
	if len(volumes) > 0 && !deleteVolumes {
		return GroupRefusalError{Message: "Invalid Group: Group " + id +
			" still contains volumes. The delete-volumes flag is required to delete it."}
	}
	for _, volume := range volumes {
		if s.hasAttachedStatus(volume) {
			return GroupRefusalError{Message: "Invalid Group: Volume in group " + id +
				" is attached. Need to detach first."}
		}
		for _, snapshot := range s.snapshots {
			if snapshot.VolumeID == volume.ID {
				return GroupRefusalError{Message: "Invalid Group: Volume in group still has dependent snapshots."}
			}
		}
	}
	if copying {
		reason := "Group must not have attached volumes, volumes with snapshots, or dependent group snapshots"
		if deleteVolumes {
			reason = "Group status must be available or error and must not have dependent group snapshots"
		}
		return GroupRefusalError{Message: "Invalid Group: Cannot delete group " + id + ". " + reason +
			", and it cannot be the source for an ongoing group or group snapshot creation."}
	}
	if s.consistencyTypeLocked(group.GroupTypeID) {
		group.State = domain.StateError
		for _, volume := range volumes {
			s.updateState(volume, domain.StateError)
		}
		return nil
	}
	for _, volume := range volumes {
		s.removeVolumeLocked(volume)
	}
	s.groups = slices.Delete(s.groups, index, index+1)
	return nil
}

// removeVolumeLocked deletes a volume with its transfers and attachments.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L2108-L2148
func (s *Service) removeVolumeLocked(volume domain.Volume) {
	for id, transfer := range s.transfers {
		if transfer.VolumeID == volume.ID {
			delete(s.transfers, id)
		}
	}
	s.detachAllLocked(&volume)
	s.forgetVolumeLocked(volume.ID)
}

// UpdateGroup renames a group and moves volumes in and out of it. A change of
// names alone also makes the group available. The reference driver cannot change
// the volumes of a consistency group, which leaves it and every named volume in error.
func (s *Service) UpdateGroup(id string, update GroupUpdate) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.groupIndexLocked(id)
	if index < 0 {
		return ErrGroupNotFound
	}
	group := &s.groups[index]
	name, description := update.Name, update.Description
	if name != nil && group.Name.Valid && group.Name.Value == *name {
		name = nil
	}
	if description != nil && group.Description.Valid && group.Description.Value == *description {
		description = nil
	}
	add, remove := splitVolumeList(update.AddVolumes), splitVolumeList(update.RemoveVolumes)
	if both := intersect(add, remove); len(both) > 0 {
		return GroupRefusalError{Message: "Invalid volume: UUIDs ['" + strings.Join(both, "', '") +
			"'] are in both add and remove volume list."}
	}
	add = slices.DeleteFunc(add, func(volumeID string) bool {
		return s.volumes[volumeID].GroupID == id
	})
	for _, volumeID := range add {
		if err := s.checkAddedVolumeLocked(*group, volumeID, update.Admin); err != nil {
			return err
		}
	}
	if err := s.checkRemovedVolumesLocked(*group, remove); err != nil {
		return err
	}
	changesVolumes := len(add) > 0 || len(remove) > 0
	if name == nil && description == nil && !changesVolumes {
		return GroupRefusalError{Message: "Invalid Group: Cannot update group " + group.ID +
			" because no valid name, description, add_volumes, or remove_volumes were provided."}
	}
	if changesVolumes && group.State != domain.StateAvailable {
		return GroupRefusalError{Message: "Invalid Group: Group status must be available."}
	}
	if name != nil {
		group.Name = domain.NullableText{Value: *name, Valid: true}
	}
	if description != nil {
		group.Description = domain.NullableText{Value: *description, Valid: true}
	}
	group.State = domain.StateAvailable
	if changesVolumes && s.consistencyTypeLocked(group.GroupTypeID) {
		group.State = domain.StateError
		s.failGroupVolumesLocked(add)
		s.failGroupVolumesLocked(remove)
		return nil
	}
	for _, volumeID := range add {
		volume := s.volumes[volumeID]
		volume.GroupID = id
		s.volumes[volumeID] = volume
	}
	for _, volumeID := range remove {
		volume := s.volumes[volumeID]
		volume.GroupID = ""
		s.volumes[volumeID] = volume
	}
	return nil
}

var groupRemovableStates = []domain.State{domain.StateAvailable, domain.StateInUse, domain.StateError, "error_deleting"}

func (s *Service) checkRemovedVolumesLocked(group domain.Group, remove []string) error {
	for _, volume := range s.groupVolumesLocked(group.ID) {
		if slices.Contains(remove, volume.ID) && !slices.Contains(groupRemovableStates, volume.State) {
			return GroupRefusalError{Message: "Invalid volume: Cannot remove volume " + volume.ID +
				" from group " + group.ID + " because volume is in an invalid state: " + string(volume.State) +
				". Valid states are: ('available', 'in-use', 'error', 'error_deleting')."}
		}
	}
	for _, volumeID := range remove {
		if volume, ok := s.volumes[volumeID]; !ok || volume.GroupID != group.ID {
			return GroupRefusalError{Message: "Invalid volume: Cannot remove volume " + volumeID + " from group " +
				group.ID + " because it is not in the group."}
		}
	}
	return nil
}

func (s *Service) checkAddedVolumeLocked(group domain.Group, volumeID string, admin bool) error {
	refuse := func(reason string) error {
		return GroupRefusalError{Message: "Invalid volume: Cannot add volume " + volumeID + " to group " +
			group.ID + " " + reason}
	}
	volume, ok := s.volumes[volumeID]
	if !ok || !admin && volume.ProjectID != group.ProjectID {
		return refuse("because volume cannot be found.")
	}
	if volume.GroupID != "" {
		return refuse("because it is already in group " + volume.GroupID + ".")
	}
	if volume.ProjectID != group.ProjectID {
		return refuse("as they belong to different projects.")
	}
	typeID := EffectiveVolumeTypeID(volume.TypeID)
	if !slices.Contains(group.VolumeTypeIDs, typeID) {
		return refuse("because volume type " + typeID + " is not supported by the group.")
	}
	if volume.State != domain.StateAvailable && volume.State != domain.StateInUse {
		return refuse("because volume is in an invalid state: " + string(volume.State) +
			". Valid states are: ('available', 'in-use').")
	}
	if !group.Scheduled || volume.Unscheduled {
		return errGroupWithoutHost
	}
	return nil
}

// ResetGroup sets the status an administrator names.
func (s *Service) ResetGroup(id string, state domain.State) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.groupIndexLocked(id)
	if index < 0 {
		return ErrGroupNotFound
	}
	s.groups[index].State = state
	return nil
}

func (s *Service) checkGroupQuotaLocked(projectID string) error {
	limit := s.quotaLimitLocked(projectID, "groups")
	if limit >= 0 && s.quotaUsageLocked(projectID)["groups"]+1 > limit {
		return groupQuotaError(limit)
	}
	return nil
}

func (s *Service) groupIndexLocked(id string) int {
	return slices.IndexFunc(s.groups, func(group domain.Group) bool { return group.ID == id })
}

func (s *Service) typeInGroupLocked(typeID string) bool {
	return slices.ContainsFunc(s.groups, func(group domain.Group) bool {
		return slices.Contains(group.VolumeTypeIDs, typeID)
	})
}

func splitVolumeList(list string) []string {
	if list == "" {
		return nil
	}
	return strings.Split(strings.Trim(list, ","), ",")
}

func intersect(first, second []string) []string {
	var both []string
	for _, value := range first {
		if slices.Contains(second, value) {
			both = append(both, value)
		}
	}
	return both
}

func cloneGroup(group domain.Group) domain.Group {
	group.VolumeTypeIDs = slices.Clone(group.VolumeTypeIDs)
	return group
}
