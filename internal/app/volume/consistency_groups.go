package volume

import (
	"errors"
	"strconv"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	stateCreating domain.State = "creating"
	stateUpdating domain.State = "updating"

	GroupLimitQuotaKind = "GroupLimitExceeded"

	frozenBackendMessage = "Invalid input received: " +
		"Modification operations are not allowed on frozen storage backends."
)

var (
	ErrGroupNotProceedable = errors.New(
		"Invalid Group: Originating group status must be one of 'available, creating' values")

	errGroupWithoutHost = GroupRefusalError{Message: "Invalid volume: volume is not assigned to a host"}
)

// GroupRefusalError is a request Cinder rejects with a 400 and this message.
type GroupRefusalError struct {
	Message string
}

func (e GroupRefusalError) Error() string { return e.Message }

// NewConsistencyGroup is a consistency group create request.
type NewConsistencyGroup struct {
	ProjectID        string
	Name             domain.NullableText
	Description      domain.NullableText
	VolumeTypes      []string
	AvailabilityZone *string
}

// CreateConsistencyGroup stores a group in the state the reference backend
// leaves it: the LVM driver implements no group operation, so it ends in error.
func (s *Service) CreateConsistencyGroup(request NewConsistencyGroup) (domain.Group, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	groupTypeID := s.cgsnapshotTypeIDLocked()
	if groupTypeID == "" {
		return domain.Group{}, GroupRefusalError{Message: "Group type " + DefaultCGSnapshotGroupTypeName +
			" not found. Rerun migration script to create the default cgsnapshot type."}
	}
	typeIDs, err := s.groupVolumeTypeIDs(request.VolumeTypes)
	if err != nil {
		return domain.Group{}, err
	}
	zone, err := groupZone(request.AvailabilityZone)
	if err != nil {
		return domain.Group{}, err
	}
	if err := s.checkGroupQuotaLocked(request.ProjectID); err != nil {
		return domain.Group{}, err
	}
	group := domain.Group{
		ID: s.newID(), ProjectID: request.ProjectID, Name: request.Name, Description: request.Description,
		State: domain.StateError, AvailabilityZone: zone, GroupTypeID: groupTypeID, VolumeTypeIDs: typeIDs,
		CreatedAt: s.now(), Scheduled: s.groupSchedulableLocked(typeIDs),
	}
	s.groups = append(s.groups, group)
	return cloneGroup(group), nil
}

// ConsistencyGroupID returns the group's ID when it is a consistency group. A
// volume view shows it, because Cinder keeps every group in one table.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/views/volumes.py#L168-L176
func (s *Service) ConsistencyGroupID(groupID string) string {
	if groupID == "" {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	index := s.groupIndexLocked(groupID)
	if index < 0 || !s.consistencyTypeLocked(s.groups[index].GroupTypeID) {
		return ""
	}
	return groupID
}

func (s *Service) consistencyTypeLocked(groupTypeID string) bool {
	return groupTypeID == s.cgsnapshotTypeIDLocked()
}

// failGroupVolumesLocked leaves volumes as Cinder does when the driver
// implements no consistency group operation.
func (s *Service) failGroupVolumesLocked(volumeIDs []string) {
	for _, id := range volumeIDs {
		s.updateState(s.volumes[id], domain.StateError)
	}
}

func groupQuotaError(limit int) error {
	return QuotaExceededError{Kind: GroupLimitQuotaKind,
		Message: "Maximum number of groups allowed (" + strconv.Itoa(limit) + ") exceeded"}
}
