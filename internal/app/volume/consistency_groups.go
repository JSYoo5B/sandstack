package volume

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

const (
	stateCreating domain.State = "creating"

	GroupLimitQuotaKind = "GroupLimitExceeded"

	frozenBackendMessage = "Invalid input received: " +
		"Modification operations are not allowed on frozen storage backends."
)

var (
	ErrGroupVolumeUnsupported = errors.New("SandStack does not support volumes in a consistency group.")
	ErrGroupNotProceedable    = errors.New(
		"Invalid Group: Originating group status must be one of 'available, creating' values")
)

// GroupRefusalError is a request Cinder rejects with a 400 and this message.
type GroupRefusalError struct {
	Message string
}

func (e GroupRefusalError) Error() string { return e.Message }

// GroupVolumeHostError stands for Cinder failing to read the host of an
// unscheduled group.
type GroupVolumeHostError struct{}

func (e GroupVolumeHostError) Error() string { return "group has no host" }

// NewConsistencyGroup is a consistency group create request.
type NewConsistencyGroup struct {
	ProjectID        string
	Name             domain.NullableText
	Description      domain.NullableText
	VolumeTypes      []string
	AvailabilityZone *string
}

// ConsistencyGroupUpdate holds the fields of an update request. The volume
// lists are comma-separated and empty when absent.
type ConsistencyGroupUpdate struct {
	Name          *string
	Description   *string
	AddVolumes    string
	RemoveVolumes string
}

// CreateConsistencyGroup stores a group in the state the reference backend
// leaves it: the LVM driver implements no group operation, so it ends in error.
func (s *Service) CreateConsistencyGroup(request NewConsistencyGroup) (domain.ConsistencyGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	typeIDs := make([]string, len(request.VolumeTypes))
	for i, selector := range request.VolumeTypes {
		volumeType, ok := s.findVolumeType(selector)
		if !ok {
			return domain.ConsistencyGroup{},
				VolumeTypeNotFoundError{Selector: selector, ByName: !uuids.IsLike(selector)}
		}
		typeIDs[i] = volumeType.ID
	}
	zone := StandardAvailabilityZone
	if request.AvailabilityZone != nil {
		zone = *request.AvailabilityZone
	}
	if zone != StandardAvailabilityZone {
		return domain.ConsistencyGroup{}, GroupRefusalError{
			Message: "Invalid input received: Availability zone '" + zone + "' is invalid."}
	}
	if err := s.checkGroupQuotaLocked(request.ProjectID); err != nil {
		return domain.ConsistencyGroup{}, err
	}
	scheduled := s.volumeBackendActive()
	for _, typeID := range typeIDs {
		scheduled = scheduled && s.scheduleFailureLocked(typeID, 0) == ""
	}
	group := domain.ConsistencyGroup{
		ID: s.newID(), ProjectID: request.ProjectID, Name: request.Name, Description: request.Description,
		State: domain.StateError, AvailabilityZone: zone, VolumeTypeIDs: typeIDs,
		CreatedAt: s.now(), Scheduled: scheduled,
	}
	s.consistencyGroups = append(s.consistencyGroups, group)
	return cloneConsistencyGroup(group), nil
}

// CreateConsistencyGroupFromSource reports why Cinder cannot copy a group: a
// source holds no volumes. When no backend can host the copy, Cinder leaves it
// behind in creating.
func (s *Service) CreateConsistencyGroupFromSource(
	projectID, sourceID string, name, description domain.NullableText,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.consistencyGroupIndexLocked(sourceID)
	if index < 0 {
		return ErrGroupNotFound
	}
	if err := s.checkGroupQuotaLocked(projectID); err != nil {
		return err
	}
	source := s.consistencyGroups[index]
	if source.Scheduled && s.volumeBackendActive() {
		return GroupRefusalError{Message: "Invalid Group: Source Group is empty. No group will be created."}
	}
	group := domain.ConsistencyGroup{
		ID: s.newID(), ProjectID: projectID, Name: name, Description: description, State: stateCreating,
		AvailabilityZone: source.AvailabilityZone, CreatedAt: s.now(), Scheduled: source.Scheduled,
	}
	s.consistencyGroups = append(s.consistencyGroups, group)
	return GroupRefusalError{Message: "Invalid Group: No valid host to create group " + group.ID + "."}
}

func (s *Service) checkGroupQuotaLocked(projectID string) error {
	limit := s.quotaLimitLocked(projectID, "groups")
	if limit >= 0 && s.quotaUsageLocked(projectID)["groups"]+1 > limit {
		return QuotaExceededError{Kind: GroupLimitQuotaKind,
			Message: "Maximum number of groups allowed (" + strconv.Itoa(limit) + ") exceeded"}
	}
	return nil
}

// ConsistencyGroup returns a group of any project.
func (s *Service) ConsistencyGroup(id string) (domain.ConsistencyGroup, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	index := s.consistencyGroupIndexLocked(id)
	if index < 0 {
		return domain.ConsistencyGroup{}, false
	}
	return cloneConsistencyGroup(s.consistencyGroups[index]), true
}

// ConsistencyGroups returns the project's groups, or every group for an empty project.
func (s *Service) ConsistencyGroups(projectID string) []domain.ConsistencyGroup {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var groups []domain.ConsistencyGroup
	for _, group := range s.consistencyGroups {
		if projectID == "" || group.ProjectID == projectID {
			groups = append(groups, cloneConsistencyGroup(group))
		}
	}
	return groups
}

// DeleteConsistencyGroup removes an unscheduled group. The reference driver
// cannot delete a scheduled one, which is left in error.
func (s *Service) DeleteConsistencyGroup(id string, force bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.consistencyGroupIndexLocked(id)
	if index < 0 {
		return ErrGroupNotFound
	}
	group := &s.consistencyGroups[index]
	switch {
	case !group.Scheduled:
		s.consistencyGroups = slices.Delete(s.consistencyGroups, index, index+1)
		return nil
	case s.serviceStates[VolumeServiceTopic].frozen:
		return GroupRefusalError{Message: frozenBackendMessage}
	case !force && group.State != domain.StateAvailable && group.State != domain.StateError:
		return GroupRefusalError{Message: "Invalid Group: Group status must be available or error, " +
			"but current status is: " + string(group.State)}
	}
	group.State = domain.StateError
	return nil
}

// UpdateConsistencyGroup renames a group, which also makes it available.
// Adding volumes fails in the reference driver and leaves them in error.
func (s *Service) UpdateConsistencyGroup(id string, update ConsistencyGroupUpdate) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.consistencyGroupIndexLocked(id)
	if index < 0 {
		return ErrGroupNotFound
	}
	group := &s.consistencyGroups[index]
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
	for _, volumeID := range add {
		if err := s.checkAddedVolumeLocked(*group, volumeID); err != nil {
			return err
		}
	}
	if len(remove) > 0 {
		return GroupRefusalError{Message: "Invalid volume: Cannot remove volume " + remove[0] + " from group " +
			group.ID + " because it is not in the group."}
	}
	if name == nil && description == nil && len(add) == 0 {
		return GroupRefusalError{Message: "Invalid Group: Cannot update group " + group.ID +
			" because no valid name, description, add_volumes, or remove_volumes were provided."}
	}
	if len(add) > 0 && group.State != domain.StateAvailable {
		return GroupRefusalError{Message: "Invalid Group: Group status must be available."}
	}
	if name != nil {
		group.Name = domain.NullableText{Value: *name, Valid: true}
	}
	if description != nil {
		group.Description = domain.NullableText{Value: *description, Valid: true}
	}
	group.State = domain.StateAvailable
	if len(add) > 0 {
		group.State = domain.StateError
		for _, volumeID := range add {
			volume := s.volumes[volumeID]
			volume.State = domain.StateError
			s.volumes[volumeID] = volume
		}
	}
	return nil
}

func (s *Service) checkAddedVolumeLocked(group domain.ConsistencyGroup, volumeID string) error {
	refuse := func(reason string) error {
		return GroupRefusalError{Message: "Invalid volume: Cannot add volume " + volumeID + " to group " +
			group.ID + " " + reason}
	}
	volume, ok := s.volumes[volumeID]
	if !ok {
		return refuse("because volume cannot be found.")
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
	if !group.Scheduled {
		return GroupVolumeHostError{}
	}
	return nil
}

// ResetConsistencyGroup sets the status an administrator names.
func (s *Service) ResetConsistencyGroup(id string, state domain.State) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.consistencyGroupIndexLocked(id)
	if index < 0 {
		return ErrGroupNotFound
	}
	s.consistencyGroups[index].State = state
	return nil
}

// CheckCgsnapshotCreate reports why Cinder cannot snapshot a group, which
// never holds a volume.
func (s *Service) CheckCgsnapshotCreate(id string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	index := s.consistencyGroupIndexLocked(id)
	switch {
	case index < 0:
		return ErrGroupNotFound
	case s.consistencyGroups[index].Scheduled && s.serviceStates[VolumeServiceTopic].frozen:
		return GroupRefusalError{Message: frozenBackendMessage}
	}
	return GroupRefusalError{Message: "Invalid Group: Source group cannot be empty or in 'creating' or " +
		"'updating' state. No group snapshot will be created."}
}

func (s *Service) consistencyGroupIndexLocked(id string) int {
	return slices.IndexFunc(s.consistencyGroups, func(group domain.ConsistencyGroup) bool { return group.ID == id })
}

func (s *Service) typeInGroupLocked(typeID string) bool {
	return slices.ContainsFunc(s.consistencyGroups, func(group domain.ConsistencyGroup) bool {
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

func cloneConsistencyGroup(group domain.ConsistencyGroup) domain.ConsistencyGroup {
	group.VolumeTypeIDs = slices.Clone(group.VolumeTypeIDs)
	return group
}
