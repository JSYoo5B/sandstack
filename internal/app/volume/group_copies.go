package volume

import (
	"cmp"
	"errors"
	"maps"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// NewGroupCopy is a request to create a group from a group snapshot or, when
// none is named, from a source group.
type NewGroupCopy struct {
	ProjectID       string
	UserID          string
	Name            domain.NullableText
	Description     domain.NullableText
	GroupSnapshotID string
	SourceGroupID   string
}

type groupMemberSource struct {
	volume        domain.Volume
	snapshotID    string
	snapshotState domain.State
	imageMetadata map[string]string
}

// CopyGroup creates a group and one volume for each member of its source, all
// available at once. When no backend can host the copy, Cinder leaves it behind
// in creating. A source volume that is in use leaves the copy in error, and so
// does a consistency group, which the reference driver cannot copy.
//
// Cinder commits the quota of the copy first and does not return it when a
// later step fails.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/group/api.py#L250-L251
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/group/api.py#L332-L341
func (s *Service) CopyGroup(request NewGroupCopy) (domain.Group, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	source, members, err := s.groupCopySourceLocked(request)
	if err != nil {
		return domain.Group{}, err
	}
	if err := s.checkGroupQuotaLocked(request.ProjectID); err != nil {
		return domain.Group{}, copyRefusal(err)
	}
	group := domain.Group{
		ID: s.newID(), ProjectID: request.ProjectID, UserID: request.UserID,
		Name: request.Name, Description: request.Description, GroupTypeID: source.GroupTypeID,
		VolumeTypeIDs: slices.Clone(source.VolumeTypeIDs), AvailabilityZone: source.AvailabilityZone,
		GroupSnapshotID: request.GroupSnapshotID, SourceGroupID: request.SourceGroupID,
		State: stateCreating, Scheduled: source.Scheduled, CreatedAt: s.now().UTC(),
	}
	size := 0
	for _, member := range members {
		size += member.volume.Size
	}
	if !group.Scheduled || !s.volumeBackendActive() ||
		size > 0 && !hasCapacity(s.poolCapabilitiesLocked(), size) {
		s.groups = append(s.groups, group)
		return domain.Group{}, GroupRefusalError{
			Message: "Invalid Group: No valid host to create group " + group.ID + "."}
	}
	if len(members) == 0 {
		empty := "Source Group is empty."
		if request.GroupSnapshotID != "" {
			empty = "Group snapshot is empty."
		}
		s.offsetQuotaUsageLocked(request.ProjectID, map[string]int{"groups": 1})
		return domain.Group{}, GroupRefusalError{Message: "Invalid Group: " + empty + " No group will be created."}
	}
	volumeIDs, err := s.createGroupMembersLocked(group, request, members)
	if err != nil {
		for _, id := range volumeIDs {
			s.removeVolumeLocked(s.volumes[id])
		}
		s.offsetQuotaUsageLocked(request.ProjectID, map[string]int{"groups": 1})
		return domain.Group{}, copyRefusal(err)
	}
	group.State = domain.StateAvailable
	inUse := request.GroupSnapshotID == "" && slices.ContainsFunc(members, func(member groupMemberSource) bool {
		return member.volume.State != domain.StateAvailable
	})
	if inUse || s.consistencyTypeLocked(group.GroupTypeID) {
		group.State = domain.StateError
	}
	for i, id := range volumeIDs {
		delete(s.creations, id)
		volume := s.volumes[id]
		volume.Unscheduled, volume.State = false, group.State
		if original := members[i]; group.State == domain.StateAvailable && original.volume.Bootable {
			volume.Bootable = true
			volume.ImageMetadata = maps.Clone(original.imageMetadata)
		}
		s.volumes[id] = volume
	}
	s.groups = append(s.groups, group)
	return cloneGroup(group), nil
}

func (s *Service) groupCopySourceLocked(request NewGroupCopy) (domain.Group, []groupMemberSource, error) {
	sourceID := request.SourceGroupID
	if request.GroupSnapshotID != "" {
		index := s.groupSnapshotIndexLocked(request.GroupSnapshotID)
		if index < 0 {
			return domain.Group{}, nil, ErrGroupSnapshotNotFound
		}
		sourceID = s.groupSnapshots[index].GroupID
	}
	index := s.groupIndexLocked(sourceID)
	if index < 0 {
		return domain.Group{}, nil, ErrGroupNotFound
	}
	var members []groupMemberSource
	if request.GroupSnapshotID == "" {
		for _, volume := range s.groupVolumesLocked(sourceID) {
			members = append(members, groupMemberSource{volume: volume, imageMetadata: volume.ImageMetadata})
		}
		return s.groups[index], members, nil
	}
	for _, snapshot := range s.snapshots {
		if snapshot.GroupSnapshotID == request.GroupSnapshotID {
			members = append(members, groupMemberSource{
				volume: s.volumes[snapshot.VolumeID], snapshotID: snapshot.ID,
				snapshotState: snapshot.State, imageMetadata: snapshot.ImageMetadata,
			})
		}
	}
	slices.SortFunc(members, func(a, b groupMemberSource) int {
		return cmp.Or(a.volume.CreatedAt.Compare(b.volume.CreatedAt), cmp.Compare(a.volume.ID, b.volume.ID))
	})
	return s.groups[index], members, nil
}

func (s *Service) createGroupMembersLocked(
	group domain.Group, request NewGroupCopy, members []groupMemberSource,
) ([]string, error) {
	var ids []string
	creator := owner{
		projectID: request.ProjectID, userID: request.UserID, groupID: group.ID,
		fromGroupSnapshot: request.GroupSnapshotID != "",
	}
	for _, member := range members {
		source := volumeSource{typeID: member.volume.TypeID}
		creator.sizeTypeID = member.volume.TypeID
		if member.snapshotID != "" {
			if member.snapshotState != domain.StateAvailable {
				return ids, GroupRefusalError{
					Message: "Invalid snapshot: Originating snapshot status must be one of 'available' values"}
			}
			source.snapshotID = member.snapshotID
		} else {
			if member.volume.State != domain.StateAvailable && member.volume.State != domain.StateInUse {
				return ids, GroupRefusalError{
					Message: "Invalid volume: Originating source volume status must be one of 'available, in-use' values"}
			}
			source.volumeID = member.volume.ID
		}
		volume, err := s.createVolume(creator, "", "", member.volume.Size, nil, source)
		if err != nil {
			return ids, err
		}
		ids = append(ids, volume.ID)
	}
	return ids, nil
}

// copyRefusal turns a quota or zone error into the 400 that Cinder's copy routes answer
// for any failure.
func copyRefusal(err error) error {
	var exceeded QuotaExceededError
	if errors.As(err, &exceeded) {
		return GroupRefusalError{Message: exceeded.Message}
	}
	var zones TypeAvailabilityZonesError
	if errors.As(err, &zones) {
		return GroupRefusalError{Message: zones.Error()}
	}
	return err
}
