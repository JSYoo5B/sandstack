package volume

import (
	"errors"
	"maps"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrGroupSnapshotNotFound = errors.New("group snapshot not found")
	ErrSnapshotInGroup       = errors.New("snapshot belongs to a group snapshot")
)

const emptyGroupSnapshotMessage = "Invalid Group: Source group cannot be empty or in 'creating' or " +
	"'updating' state. No group snapshot will be created."

type NewGroupSnapshot struct {
	ProjectID   string
	UserID      string
	GroupID     string
	Name        domain.NullableText
	Description domain.NullableText
	Admin       bool
	Authorize   func(volumeProjectID string) error
}

// CreateGroupSnapshot snapshots every volume of a group, in use or not. The
// snapshots are available at once. Those of a consistency group stay in creating,
// because Cinder does not catch the reference driver's NotImplementedError.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L4207-L4262
func (s *Service) CreateGroupSnapshot(request NewGroupSnapshot) (domain.GroupSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.groupIndexLocked(request.GroupID)
	if index < 0 {
		return domain.GroupSnapshot{}, ErrGroupNotFound
	}
	group := s.groups[index]
	if s.frozenLocked(!group.Scheduled) {
		return domain.GroupSnapshot{}, GroupRefusalError{Message: frozenBackendMessage}
	}
	volumes := s.groupVolumesLocked(group.ID)
	if len(volumes) == 0 || group.State == stateCreating || group.State == stateUpdating {
		return domain.GroupSnapshot{}, GroupRefusalError{Message: emptyGroupSnapshotMessage}
	}
	for _, volume := range volumes {
		if request.Authorize != nil {
			if err := request.Authorize(volume.ProjectID); err != nil {
				return domain.GroupSnapshot{}, err
			}
		}
		if reason := snapshotRefusal(volume); reason != "" {
			return domain.GroupSnapshot{}, GroupRefusalError{Message: "Invalid volume: " + reason}
		}
	}
	viewer := TypeViewer{ProjectID: request.ProjectID, Admin: request.Admin}
	for _, volume := range volumes {
		if err := s.checkCreatedTypeAccess(viewer, volume.TypeID); err != nil {
			return domain.GroupSnapshot{}, err
		}
	}
	if err := s.checkGroupSnapshotQuotaLocked(request.ProjectID, volumes); err != nil {
		return domain.GroupSnapshot{}, err
	}
	state := domain.StateAvailable
	if s.consistencyTypeLocked(group.GroupTypeID) {
		state = domain.StateCreating
	}
	created := domain.GroupSnapshot{
		ID: s.newID(), ProjectID: request.ProjectID, UserID: request.UserID, GroupID: group.ID,
		GroupTypeID: group.GroupTypeID, Name: request.Name, Description: request.Description,
		State: state, CreatedAt: s.now().UTC(),
	}
	s.groupSnapshots = append(s.groupSnapshots, created)
	for _, volume := range volumes {
		snapshot := domain.Snapshot{
			ID: s.newID(), ProjectID: request.ProjectID, UserID: request.UserID, VolumeID: volume.ID,
			GroupSnapshotID: created.ID, Name: request.Name, Description: request.Description,
			Size: volume.Size, CreatedAt: created.CreatedAt, UpdatedAt: created.CreatedAt,
			State: state, Metadata: map[string]string{},
		}
		if volume.Bootable && state == domain.StateAvailable {
			snapshot.ImageMetadata = maps.Clone(volume.ImageMetadata)
		}
		s.snapshots[snapshot.ID] = snapshot
	}
	return created, nil
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1112-L1144
func snapshotRefusal(volume domain.Volume) string {
	switch {
	case volume.Unscheduled:
		return "The snapshot cannot be created because volume has not been scheduled to any host."
	case volume.State == stateMaintenance:
		return "The snapshot cannot be created when the volume is in maintenance mode."
	case !migrationSettled(volume):
		return "Snapshot cannot be created while volume is migrating."
	case volume.State == domain.StateError:
		return "The snapshot cannot be created when the volume is in error status."
	case strings.HasPrefix(string(volume.State), "replica_"):
		return "Snapshot of secondary replica is not allowed."
	}
	return ""
}

// checkGroupSnapshotQuotaLocked reserves the snapshots of all member volumes at once.
func (s *Service) checkGroupSnapshotQuotaLocked(projectID string, volumes []domain.Volume) error {
	deltas, size := map[string]int{}, 0
	for _, volume := range volumes {
		typeName := s.VolumeTypeName(volume.TypeID)
		size += volume.Size
		deltas["snapshots"]++
		deltas["gigabytes"] += volume.Size
		deltas["snapshots_"+typeName]++
		deltas["gigabytes_"+typeName] += volume.Size
	}
	return s.checkCreateQuotaLocked(projectID, "snapshots", size, deltas)
}

// GroupSnapshot returns a group snapshot of any project.
func (s *Service) GroupSnapshot(id string) (domain.GroupSnapshot, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	index := s.groupSnapshotIndexLocked(id)
	if index < 0 {
		return domain.GroupSnapshot{}, false
	}
	return s.groupSnapshots[index], true
}

// GroupSnapshots returns the project's group snapshots, or all of them with
// allProjects.
func (s *Service) GroupSnapshots(projectID string, allProjects bool) []domain.GroupSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var snapshots []domain.GroupSnapshot
	for _, snapshot := range s.groupSnapshots {
		if allProjects || snapshot.ProjectID == projectID {
			snapshots = append(snapshots, snapshot)
		}
	}
	return snapshots
}

// DeleteGroupSnapshot removes a group snapshot and its snapshots. Those of a
// consistency group stay in deleting, because Cinder does not catch the
// reference driver's NotImplementedError.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L4377-L4434
func (s *Service) DeleteGroupSnapshot(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.groupSnapshotIndexLocked(id)
	if index < 0 {
		return ErrGroupSnapshotNotFound
	}
	target := s.groupSnapshots[index]
	if group := s.groupIndexLocked(target.GroupID); group >= 0 && s.frozenLocked(!s.groups[group].Scheduled) {
		return ErrBackendFrozen
	}
	copying := slices.ContainsFunc(s.groups, func(group domain.Group) bool {
		return group.GroupSnapshotID == id && group.State == stateCreating
	})
	if copying || target.State != domain.StateAvailable && target.State != domain.StateError {
		return GroupRefusalError{Message: "Invalid GroupSnapshot: GroupSnapshot status must be available or " +
			"error, and no Group can be currently using it as source for its creation."}
	}
	stuck := s.consistencyTypeLocked(target.GroupTypeID)
	if stuck {
		s.groupSnapshots[index].State = domain.StateDeleting
	}
	for snapshotID, snapshot := range s.snapshots {
		switch {
		case snapshot.GroupSnapshotID != id:
		case stuck:
			snapshot.State, snapshot.UpdatedAt = domain.StateDeleting, s.now().UTC()
			s.snapshots[snapshotID] = snapshot
		default:
			s.forgetSnapshotLocked(snapshotID)
		}
	}
	if stuck {
		return nil
	}
	s.groupSnapshots = slices.Delete(s.groupSnapshots, index, index+1)
	return nil
}

// ResetGroupSnapshot sets the status an administrator names.
func (s *Service) ResetGroupSnapshot(id string, state domain.State) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.groupSnapshotIndexLocked(id)
	if index < 0 {
		return ErrGroupSnapshotNotFound
	}
	s.groupSnapshots[index].State = state
	return nil
}

func (s *Service) groupSnapshotIndexLocked(id string) int {
	return slices.IndexFunc(s.groupSnapshots, func(snapshot domain.GroupSnapshot) bool { return snapshot.ID == id })
}

func (s *Service) groupHasSnapshotsLocked(groupID string) bool {
	return slices.ContainsFunc(s.groupSnapshots, func(snapshot domain.GroupSnapshot) bool {
		return snapshot.GroupID == groupID
	})
}
