package volume

import (
	"errors"
	"strconv"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	stateCreating domain.State = "creating"

	GroupLimitQuotaKind = "GroupLimitExceeded"

	frozenBackendMessage = "Invalid input received: " +
		"Modification operations are not allowed on frozen storage backends."
)

var (
	ErrGroupVolumeUnsupported = errors.New("SandStack does not support volumes in a consistency group.")
	ErrGroupCopyUnsupported   = errors.New("SandStack does not support group snapshots or group copies.")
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

// CreateConsistencyGroupFromSource reports why Cinder cannot copy a group: a
// source holds no volumes. When no backend can host the copy, Cinder leaves it
// behind in creating.
func (s *Service) CreateConsistencyGroupFromSource(
	projectID, sourceID string, name, description domain.NullableText,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.groupIndexLocked(sourceID)
	if index < 0 {
		return ErrGroupNotFound
	}
	if err := s.checkGroupQuotaLocked(projectID); err != nil {
		return err
	}
	source := s.groups[index]
	if source.GroupTypeID != s.cgsnapshotTypeIDLocked() {
		return GroupRefusalError{Message: ErrGroupCopyUnsupported.Error()}
	}
	if source.Scheduled && s.volumeBackendActive() {
		return GroupRefusalError{Message: "Invalid Group: Source Group is empty. No group will be created."}
	}
	group := domain.Group{
		ID: s.newID(), ProjectID: projectID, Name: name, Description: description, State: stateCreating,
		AvailabilityZone: source.AvailabilityZone, CreatedAt: s.now(), Scheduled: source.Scheduled,
	}
	s.groups = append(s.groups, group)
	return GroupRefusalError{Message: "Invalid Group: No valid host to create group " + group.ID + "."}
}

func groupQuotaError(limit int) error {
	return QuotaExceededError{Kind: GroupLimitQuotaKind,
		Message: "Maximum number of groups allowed (" + strconv.Itoa(limit) + ") exceeded"}
}

// CheckCgsnapshotCreate reports why Cinder cannot snapshot a group, which
// never holds a volume.
func (s *Service) CheckCgsnapshotCreate(id string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	index := s.groupIndexLocked(id)
	switch {
	case index < 0:
		return ErrGroupNotFound
	case s.groups[index].Scheduled && s.serviceStates[VolumeServiceTopic].frozen:
		return GroupRefusalError{Message: frozenBackendMessage}
	case len(s.groupVolumesLocked(id)) > 0:
		return GroupRefusalError{Message: ErrGroupCopyUnsupported.Error()}
	}
	return GroupRefusalError{Message: "Invalid Group: Source group cannot be empty or in 'creating' or " +
		"'updating' state. No group snapshot will be created."}
}
