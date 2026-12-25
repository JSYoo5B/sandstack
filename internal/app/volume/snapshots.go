package volume

import (
	"errors"
	"maps"
	"slices"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrSnapshotNotFound      = errors.New("snapshot not found")
	ErrSnapshotStateConflict = errors.New("snapshot state does not permit the operation")
	ErrVolumeHasSnapshots    = errors.New("volume has snapshots")
)

type SnapshotCreateOptions struct {
	UserID      string
	Name        string
	Description string
	Force       bool
	Metadata    map[string]string

	EmptyName        bool
	EmptyDescription bool
	RequestID        string
	Admin            bool
}

// SnapshotSourceStateError reports a source volume whose state does not
// permit a snapshot with the requested force flag.
type SnapshotSourceStateError struct {
	VolumeID string
	State    domain.State
	Force    bool
	Refusal  string
}

func (e SnapshotSourceStateError) Error() string {
	return "volume " + e.VolumeID + " status " + string(e.State) + " does not permit a snapshot"
}

func (e SnapshotSourceStateError) Is(target error) bool {
	return target == ErrVolumeStateConflict
}

func (s *Service) CreateSnapshot(
	projectID, volumeID string,
	options SnapshotCreateOptions,
) (domain.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.readableVolume(projectID, options.Admin, volumeID)
	if !ok {
		return domain.Snapshot{}, ErrVolumeNotFound
	}
	if s.frozenLocked(volume.Unscheduled) {
		return domain.Snapshot{}, ErrBackendFrozen
	}
	refusal := snapshotRefusal(volume)
	proceeds := volume.State == domain.StateAvailable || options.Force && volume.State == domain.StateInUse
	if refusal != "" || !proceeds {
		return domain.Snapshot{}, SnapshotSourceStateError{
			VolumeID: volumeID, State: volume.State, Force: options.Force, Refusal: refusal,
		}
	}
	if err := s.checkCreatedTypeAccess(TypeViewer{ProjectID: projectID, Admin: options.Admin}, volume.TypeID); err != nil {
		return domain.Snapshot{}, err
	}
	if err := s.checkSnapshotQuotaLocked(projectID, volume); err != nil {
		return domain.Snapshot{}, err
	}
	id, err := s.allocateID()
	if err != nil {
		return domain.Snapshot{}, err
	}
	snapshot := domain.Snapshot{
		ID:        id,
		ProjectID: projectID,
		UserID:    options.UserID,
		VolumeID:  volumeID,
		Name:      domain.NullableText{Value: options.Name, Valid: options.Name != "" || options.EmptyName},
		Description: domain.NullableText{
			Value: options.Description, Valid: options.Description != "" || options.EmptyDescription,
		},
		Size:      volume.Size,
		CreatedAt: s.now().UTC(),
		State:     domain.StateCreating,
		Metadata:  copyMetadata(options.Metadata),
	}
	schedulable := volume.Unscheduled ||
		s.volumeBackendActive() && hasCapacity(s.poolCapabilitiesLocked(), volume.Size)
	s.snapshots[id] = snapshot
	s.origins[id] = messageOrigin{projectID, options.RequestID}
	s.creations[id] = pendingCreation{work: domain.StateCreating}
	accepted := cloneSnapshot(snapshot)
	if !schedulable {
		snapshot.State, snapshot.Unscheduled = domain.StateError, true
		snapshot.UpdatedAt = snapshot.CreatedAt
		s.snapshots[id] = snapshot
		delete(s.creations, id)
	} else if s.completesOperations {
		return accepted, s.finishSnapshotCreationLocked(id, false)
	}
	return accepted, nil
}

func (s *Service) GetSnapshot(projectID, snapshotID string) (domain.Snapshot, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	snapshot, ok := s.ownedSnapshot(projectID, snapshotID)
	if !ok {
		return domain.Snapshot{}, ErrSnapshotNotFound
	}
	return cloneSnapshot(snapshot), nil
}

func (s *Service) UpdateSnapshot(
	projectID, snapshotID string,
	changes TextUpdate,
) (domain.Snapshot, time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot, ok := s.ownedSnapshot(projectID, snapshotID)
	if !ok {
		return domain.Snapshot{}, time.Time{}, ErrSnapshotNotFound
	}
	before := snapshot
	if changes.Name != nil {
		snapshot.Name = *changes.Name
	}
	if changes.Description != nil {
		snapshot.Description = *changes.Description
	}
	if snapshot.Name != before.Name || snapshot.Description != before.Description {
		snapshot.UpdatedAt = s.now().UTC()
		s.snapshots[snapshotID] = snapshot
	}
	return cloneSnapshot(snapshot), before.UpdatedAt, nil
}

// ReplaceSnapshotMetadata changes only the metadata on a scoped snapshot.
func (s *Service) ReplaceSnapshotMetadata(projectID, snapshotID string, metadata map[string]string) (map[string]string, error) {
	return s.writeSnapshotMetadata(projectID, snapshotID, metadata, true)
}

// MergeSnapshotMetadata sets supplied keys and preserves the other metadata.
func (s *Service) MergeSnapshotMetadata(projectID, snapshotID string, metadata map[string]string) (map[string]string, error) {
	return s.writeSnapshotMetadata(projectID, snapshotID, metadata, false)
}

func (s *Service) writeSnapshotMetadata(
	projectID, snapshotID string,
	metadata map[string]string,
	replace bool,
) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot, ok := s.ownedSnapshot(projectID, snapshotID)
	if !ok {
		return nil, ErrSnapshotNotFound
	}
	// Stored metadata maps are immutable, including maps observed by list readers.
	switch {
	case replace:
		snapshot.Metadata = copyMetadata(metadata)
	case len(metadata) == 0:
		return maps.Clone(snapshot.Metadata), nil
	default:
		snapshot.Metadata = copyMetadata(snapshot.Metadata)
		maps.Copy(snapshot.Metadata, metadata)
	}
	s.snapshots[snapshotID] = snapshot
	return maps.Clone(snapshot.Metadata), nil
}

func cloneSnapshot(snapshot domain.Snapshot) domain.Snapshot {
	snapshot.Metadata = maps.Clone(snapshot.Metadata)
	return snapshot
}

// ListSnapshots returns the project's snapshots ordered by ID.
func (s *Service) ListSnapshots(projectID string) []domain.Snapshot {
	page, _ := s.ListSnapshotsPage(projectID, SnapshotPageOptions{Limit: -1})
	return page.Snapshots
}

type SnapshotPage struct {
	Snapshots  []domain.Snapshot
	NextMarker string
}

type SnapshotPageOptions struct {
	Filter      SnapshotFilter
	AllProjects bool
	Marker      *string
	Admin       bool
	Limit       int
	Offset      int
	Sort        SortOrder
}

type SnapshotFilter struct {
	Name             *string
	Status           *domain.State
	VolumeID         *string
	Metadata         map[string]string
	AvailabilityZone *string
	ConsumesQuota    *bool
	ProjectID        *string
	Columns          []ColumnMatch
	MatchNothing     bool
	Invalid          bool
}

func (f SnapshotFilter) matches(snapshot domain.Snapshot, zone string) bool {
	return !f.MatchNothing && (f.ProjectID == nil || snapshot.ProjectID == *f.ProjectID) && ListFilter{Name: f.Name, Status: f.Status}.matches(snapshot.Name, snapshot.State) &&
		(f.VolumeID == nil || snapshot.VolumeID == *f.VolumeID) &&
		matchesUserMetadata(f.Metadata, snapshot.Metadata) &&
		snapshotTextColumns.matches(snapshot, f.Columns) &&
		(f.AvailabilityZone == nil || *f.AvailabilityZone == zone) &&
		(f.ConsumesQuota == nil || *f.ConsumesQuota)
}

// ListSnapshotsPage returns matching snapshots after the marker in the selected order.
// A negative limit is unbounded and a full positive page exposes its last ID.
func (s *Service) ListSnapshotsPage(
	projectID string,
	options SnapshotPageOptions,
) (SnapshotPage, error) {
	s.mu.RLock()
	if options.Filter.Invalid {
		s.mu.RUnlock()
		return SnapshotPage{Snapshots: []domain.Snapshot{}}, nil
	}
	var anchor domain.Snapshot
	if options.Marker != nil {
		var ok bool
		anchor, ok = s.ownedSnapshot(projectID, *options.Marker)
		if options.AllProjects || options.Admin {
			anchor, ok = s.snapshots[*options.Marker]
		}
		if !ok || *options.Marker == "" {
			s.mu.RUnlock()
			return SnapshotPage{}, ErrSnapshotNotFound
		}
	}
	if err := snapshotSortColumns.check(options.Sort); err != nil {
		s.mu.RUnlock()
		return SnapshotPage{}, err
	}
	if options.Limit == 0 {
		s.mu.RUnlock()
		return SnapshotPage{Snapshots: []domain.Snapshot{}}, nil
	}
	snapshots := make([]domain.Snapshot, 0, len(s.snapshots))
	for _, snapshot := range s.snapshots {
		if (options.AllProjects || snapshot.ProjectID == projectID) &&
			(options.Marker == nil || snapshotSortColumns.compare(snapshot, anchor, options.Sort) > 0) &&
			options.Filter.matches(snapshot, VolumeAvailabilityZone(s.volumes[snapshot.VolumeID])) {
			snapshots = append(snapshots, snapshot)
		}
	}
	s.mu.RUnlock()
	slices.SortFunc(snapshots, func(a, b domain.Snapshot) int { return snapshotSortColumns.compare(a, b, options.Sort) })
	if options.Offset > 0 {
		snapshots = snapshots[min(options.Offset, len(snapshots)):]
	}
	var next string
	if options.Limit > 0 && len(snapshots) >= options.Limit {
		snapshots = snapshots[:options.Limit:options.Limit]
		next = snapshots[options.Limit-1].ID
	}
	for i, snapshot := range snapshots {
		snapshots[i] = cloneSnapshot(snapshot)
	}
	return SnapshotPage{Snapshots: snapshots, NextMarker: next}, nil
}

func (s *Service) DeleteSnapshot(projectID, snapshotID string) error {
	return s.deleteSnapshot(projectID, snapshotID, false)
}

// UnmanageSnapshot removes a snapshot without touching its backend.
func (s *Service) UnmanageSnapshot(projectID, snapshotID string) error {
	return s.deleteSnapshot(projectID, snapshotID, true)
}

func (s *Service) deleteSnapshot(projectID, snapshotID string, unmanage bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	snapshot, ok := s.ownedSnapshot(projectID, snapshotID)
	if !ok {
		return ErrSnapshotNotFound
	}
	if !unmanage && s.frozenLocked(s.volumes[snapshot.VolumeID].Unscheduled) {
		return ErrBackendFrozen
	}
	if snapshot.GroupSnapshotID != "" {
		return ErrSnapshotInGroup
	}
	if snapshot.State != domain.StateAvailable && snapshot.State != domain.StateError {
		return ErrSnapshotStateConflict
	}
	if unmanage && snapshotOnBackend(snapshot) {
		s.unmanaged[backendSnapshotName(snapshotID)] = unmanagedVolume{
			size: snapshot.Size, snapshot: true, origin: backendVolumeName(snapshot.VolumeID),
		}
	}
	s.forgetSnapshotLocked(snapshotID)
	return nil
}

// FinishSnapshotCreation applies a terminal outcome once.
func (s *Service) FinishSnapshotCreation(snapshotID string, failed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.finishSnapshotCreationLocked(snapshotID, failed)
}

func (s *Service) finishSnapshotCreationLocked(snapshotID string, failed bool) error {
	state := domain.StateAvailable
	if failed {
		state = domain.StateError
	}
	snapshot, ok := s.snapshots[snapshotID]
	if !ok {
		return ErrSnapshotNotFound
	}
	switch s.takeCreationLocked(snapshotID, snapshot.State) {
	case domain.StateCreating:
	case state:
		return nil
	default:
		return ErrSnapshotStateConflict
	}
	var outcome error
	if !failed && snapshot.ManageSource != "" && !s.adoptSnapshotLocked(&snapshot) {
		failed, state, outcome = true, domain.StateError, ErrSnapshotStateConflict
	}
	if !failed {
		original := s.volumes[snapshot.VolumeID]
		if original.Bootable {
			snapshot.ImageMetadata = maps.Clone(original.ImageMetadata)
		}
	}
	if !failed {
		snapshot.Progress = ""
	}
	snapshot.UpdatedAt = s.now().UTC()
	snapshot.State = state
	s.snapshots[snapshotID] = snapshot
	if failed && snapshot.GroupSnapshotID == "" && !snapshot.Managed {
		s.recordFailureLocked(snapshotID, snapshot.ProjectID, messageSnapshotResource, snapshotID,
			messageSnapshotAction, messageSnapshotFailed)
	}
	delete(s.origins, snapshotID)
	return outcome
}

func (s *Service) CreateServerSnapshot(
	projectID string, admin bool, userID, volumeID, name string,
) (domain.Snapshot, error) {
	s.mu.RLock()
	volume, ok := s.readableVolume(projectID, admin, volumeID)
	s.mu.RUnlock()
	if !ok {
		return domain.Snapshot{}, ErrVolumeNotFound
	}
	return s.CreateSnapshot(projectID, volumeID, SnapshotCreateOptions{
		UserID: userID, Name: name, Description: volume.Description.Value, Force: true, Admin: admin,
	})
}

// DeleteSnapshotMetadataKey removes one metadata key from a scoped snapshot.
func (s *Service) DeleteSnapshotMetadataKey(projectID, snapshotID, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot, ok := s.ownedSnapshot(projectID, snapshotID)
	if !ok {
		return ErrSnapshotNotFound
	}
	if _, ok := snapshot.Metadata[key]; !ok {
		return ErrMetadataKeyNotFound
	}
	snapshot.Metadata = copyMetadata(snapshot.Metadata)
	delete(snapshot.Metadata, key)
	s.snapshots[snapshotID] = snapshot
	return nil
}
