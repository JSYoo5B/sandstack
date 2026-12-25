package volume

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrBackupNotFound           = errors.New("backup not found")
	ErrBackupStateConflict      = errors.New("Invalid backup: Backup status must be available or error")
	ErrBackupHasDependents      = errors.New("Invalid backup: Incremental backups exist for this backup.")
	ErrNoIncrementalParent      = errors.New("Invalid backup: No backups available to do an incremental backup.")
	ErrBackupSnapshotMismatch   = errors.New("the snapshot does not belong to the backup volume")
	ErrBackupVolumeState        = errors.New("the volume cannot be backed up in its status")
	ErrRestoreVolumeState       = errors.New("Invalid volume: Volume to be restored to must be available")
	ErrRestoreVolumeTooSmall    = errors.New("the volume is too small to restore the backup")
	ErrBackupRestoreNotPending  = errors.New("the backup has no pending restore")
	ErrBackupCreationNotPending = errors.New("backup creation cannot change to the requested outcome")
)

const (
	backupFailReason            = "SandStack injected a backup failure."
	backupServiceNotFoundReason = "Service not found for creating backup."
	restoreVolumeNamePrefix     = "restore_backup_"
	restoreVolumeDescription    = "auto-created_from_restore_from_backup"
	restoredBackupMetadataKey   = "src_backup_id"
)

type backupRefusal struct {
	cause   error
	message string
}

func (e backupRefusal) Error() string { return e.message }

func (e backupRefusal) Unwrap() error { return e.cause }

type BackupCreateOptions struct {
	Name        *string
	Description *string
	Container   *string
	Incremental bool
	Force       bool
	SnapshotID  string
	Metadata    map[string]string

	AvailabilityZone string
	UserID           string
	RequestID        string
	Admin            bool
}

type BackupFilter struct {
	Name         *string
	Status       *domain.State
	VolumeID     *string
	ProjectID    *string
	Columns      []ColumnMatch
	MatchNothing bool
	Invalid      bool
}

func (f BackupFilter) matches(backup domain.Backup) bool {
	return !f.MatchNothing && (f.ProjectID == nil || backup.ProjectID == *f.ProjectID) && ListFilter{Name: f.Name, Status: f.Status}.matches(backup.Name, backup.State) &&
		(f.VolumeID == nil || backup.VolumeID == *f.VolumeID) &&
		backupTextColumns.matches(backup, f.Columns)
}

type BackupPage struct {
	Backups    []domain.Backup
	NextMarker string
}

type BackupPageOptions struct {
	Filter      BackupFilter
	AllProjects bool
	Marker      *string
	Admin       bool
	Limit       int
	Offset      int
	Sort        SortOrder
}

func optionalText(value *string) domain.NullableText {
	if value == nil {
		return domain.NullableText{}
	}
	return domain.NullableText{Value: *value, Valid: true}
}

func (s *Service) CreateBackup(projectID, volumeID string, options BackupCreateOptions) (domain.Backup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.readableVolume(projectID, options.Admin, volumeID)
	if !ok {
		return domain.Backup{}, ErrVolumeNotFound
	}
	var snapshot domain.Snapshot
	if options.SnapshotID != "" {
		snapshot, ok = s.readableSnapshot(projectID, options.Admin, options.SnapshotID)
		switch {
		case !ok:
			return domain.Backup{}, ErrSnapshotNotFound
		case snapshot.VolumeID != volumeID:
			return domain.Backup{}, backupRefusal{ErrBackupSnapshotMismatch, "Invalid volume: Volume " + volumeID +
				" does not match with snapshot.volume_id " + snapshot.VolumeID + "."}
		case snapshot.State != domain.StateAvailable:
			return domain.Backup{}, backupRefusal{ErrSnapshotStateConflict,
				`Invalid snapshot: Snapshot to be backed up must be available, but the current status is "` +
					string(snapshot.State) + `".`}
		}
	} else if volume.State != domain.StateAvailable && volume.State != domain.StateInUse {
		return domain.Backup{}, backupRefusal{ErrBackupVolumeState,
			`Invalid volume: Volume to be backed up must be available or in-use, but the current status is "` +
				string(volume.State) + `".`}
	} else if volume.State == domain.StateInUse && !options.Force {
		return domain.Backup{}, backupRefusal{ErrBackupVolumeState,
			"Invalid volume: Backing up an in-use volume must use the force flag."}
	}
	if err := s.checkBackupQuotaLocked(projectID, volume.Size); err != nil {
		return domain.Backup{}, err
	}
	var parentID string
	if options.Incremental {
		parent, found := s.incrementalParent(projectID, volumeID, snapshot)
		if !found {
			return domain.Backup{}, ErrNoIncrementalParent
		}
		parentID = parent.ID
	}
	id, err := s.allocateID()
	if err != nil {
		return domain.Backup{}, err
	}
	now := s.now().UTC()
	backup := domain.Backup{
		ID:          id,
		ProjectID:   projectID,
		VolumeID:    volumeID,
		SnapshotID:  options.SnapshotID,
		ParentID:    parentID,
		Name:        optionalText(options.Name),
		Description: optionalText(options.Description),
		Container:   optionalText(options.Container),
		Metadata:    maps.Clone(options.Metadata),
		Size:        volume.Size,
		State:       domain.StateCreating,
		CreatedAt:   now,

		AvailabilityZone: options.AvailabilityZone,
		UserID:           options.UserID,
	}
	s.origins[id] = messageOrigin{projectID, options.RequestID}
	if options.SnapshotID != "" {
		backup.DataTimestamp = snapshot.CreatedAt
		snapshot.State = domain.StateBackingUp
		snapshot.UpdatedAt = now
		s.snapshots[snapshot.ID] = snapshot
	} else {
		backup.DataTimestamp = now
		backup.UpdatedAt = now
		volume.PreviousState = volume.State
		s.updateState(volume, domain.StateBackingUp)
	}
	if !s.backupServiceEnabledLocked(backup.AvailabilityZone) {
		backup.State = domain.StateError
		backup.FailReason = backupServiceNotFoundReason
		s.recordFailureLocked(id, projectID, messageBackupResource, id, messageBackupAction, messageScheduleBackup)
		delete(s.origins, id)
		backup.UpdatedAt = now
		if options.SnapshotID == "" {
			volume = s.volumes[volumeID]
			previous := volume.PreviousState
			volume.PreviousState = domain.StateBackingUp
			s.updateState(volume, previous)
		}
	}
	s.backups[id] = backup
	if backup.State == domain.StateCreating {
		s.creations[id] = pendingCreation{work: domain.StateCreating, previous: volume.PreviousState}
	}
	accepted := cloneBackup(backup)
	if s.completesOperations && backup.State == domain.StateCreating {
		return accepted, s.finishBackupCreationLocked(id, false)
	}
	return accepted, nil
}

// incrementalParent runs with the service's write lock held.
func (s *Service) incrementalParent(projectID, volumeID string, snapshot domain.Snapshot) (domain.Backup, bool) {
	var candidates []domain.Backup
	for _, backup := range s.backups {
		if backup.ProjectID != projectID || backup.VolumeID != volumeID ||
			(backup.State != domain.StateAvailable && backup.State != domain.StateRestoring) ||
			(snapshot.ID != "" && !backup.DataTimestamp.Before(snapshot.CreatedAt)) {
			continue
		}
		candidates = append(candidates, backup)
	}
	if len(candidates) == 0 {
		return domain.Backup{}, false
	}
	return slices.MaxFunc(candidates, func(a, b domain.Backup) int {
		return cmp.Or(
			a.DataTimestamp.Compare(b.DataTimestamp),
			a.CreatedAt.Compare(b.CreatedAt),
			strings.Compare(a.ID, b.ID),
		)
	}), true
}

func (s *Service) GetBackup(projectID, backupID string) (domain.Backup, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	backup, ok := s.ownedBackup(projectID, backupID)
	if !ok {
		return domain.Backup{}, ErrBackupNotFound
	}
	return cloneBackup(backup), nil
}

// ListBackupsPage returns matching backups after the marker in the selected order.
// A negative limit is unbounded and a full positive page exposes its last ID.
func (s *Service) ListBackupsPage(
	projectID string,
	options BackupPageOptions,
) (BackupPage, error) {
	s.mu.RLock()
	if options.Filter.Invalid {
		s.mu.RUnlock()
		return BackupPage{Backups: []domain.Backup{}}, nil
	}
	var anchor domain.Backup
	if options.Marker != nil {
		var ok bool
		anchor, ok = s.ownedBackup(projectID, *options.Marker)
		if options.AllProjects || options.Admin {
			anchor, ok = s.backups[*options.Marker]
		}
		if !ok || *options.Marker == "" {
			s.mu.RUnlock()
			return BackupPage{}, ErrBackupNotFound
		}
	}
	if err := backupSortColumns.check(options.Sort); err != nil {
		s.mu.RUnlock()
		return BackupPage{}, err
	}
	if options.Limit == 0 {
		s.mu.RUnlock()
		return BackupPage{Backups: []domain.Backup{}}, nil
	}
	backups := make([]domain.Backup, 0, len(s.backups))
	for _, backup := range s.backups {
		if (options.AllProjects || backup.ProjectID == projectID) &&
			(options.Marker == nil || backupSortColumns.compare(backup, anchor, options.Sort) > 0) && options.Filter.matches(backup) {
			backups = append(backups, backup)
		}
	}
	s.mu.RUnlock()
	slices.SortFunc(backups, func(a, b domain.Backup) int { return backupSortColumns.compare(a, b, options.Sort) })
	if options.Offset > 0 {
		backups = backups[min(options.Offset, len(backups)):]
	}
	var next string
	if options.Limit > 0 && len(backups) >= options.Limit {
		backups = backups[:options.Limit:options.Limit]
		next = backups[options.Limit-1].ID
	}
	for i, backup := range backups {
		backups[i] = cloneBackup(backup)
	}
	return BackupPage{Backups: backups, NextMarker: next}, nil
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/api.py#L107-L118
func (s *Service) DeleteBackup(requesterProjectID, projectID, backupID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	backup, ok := s.ownedBackup(projectID, backupID)
	if !ok {
		return ErrBackupNotFound
	}
	if backup.State != domain.StateAvailable && backup.State != domain.StateError {
		return ErrBackupStateConflict
	}
	if s.hasIncrementalChildLocked(requesterProjectID, backupID) {
		return ErrBackupHasDependents
	}
	if !s.backupServiceEnabledLocked(backup.AvailabilityZone) {
		return ErrNoBackupService
	}
	if parent, found := s.backups[backup.ParentID]; found && parent.DependentBackups > 0 {
		parent.DependentBackups--
		s.backups[parent.ID] = parent
	}
	s.forgetBackupLocked(backupID)
	return nil
}

func (s *Service) hasIncrementalChildLocked(projectID, backupID string) bool {
	for _, other := range s.backups {
		if other.ParentID == backupID && other.ProjectID == projectID {
			return true
		}
	}
	return false
}

// FinishBackupCreation applies a terminal outcome once and releases the source.
// It overwrites a status that an administrator set meanwhile. A backup cannot
// succeed after its volume is deleted.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/backup/manager.py#L488-L626
func (s *Service) FinishBackupCreation(backupID string, failed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.finishBackupCreationLocked(backupID, failed)
}

func (s *Service) finishBackupCreationLocked(backupID string, failed bool) error {
	state := domain.StateAvailable
	if failed {
		state = domain.StateError
	}
	backup, ok := s.backups[backupID]
	if !ok {
		return ErrBackupNotFound
	}
	creation, pending := s.creations[backupID]
	switch {
	case !pending && backup.State == state:
		return nil
	case !pending:
		return ErrBackupCreationNotPending
	}
	volume, found := s.volumes[backup.VolumeID]
	if !found && !failed {
		return ErrBackupCreationNotPending
	}
	delete(s.creations, backupID)
	now := s.now().UTC()
	if snapshot, found := s.snapshots[backup.SnapshotID]; found {
		snapshot.State = domain.StateAvailable
		snapshot.UpdatedAt = now
		s.snapshots[snapshot.ID] = snapshot
	} else if backup.SnapshotID == "" && volume.ID != "" {
		volume.PreviousState = domain.StateBackingUp
		s.updateState(volume, creation.previous)
	}
	if failed {
		s.recordFailureLocked(backupID, backup.ProjectID, messageBackupResource, backupID,
			messageBackupAction, messageBackupFailed)
		backup.FailReason = backupFailReason
	} else {
		backup.Size = volume.Size
		backup.Source = domain.BackupSource{
			Name:            volume.Name,
			Description:     volume.Description,
			Metadata:        maps.Clone(volume.Metadata),
			ImageMetadata:   maps.Clone(volume.ImageMetadata),
			TypeID:          volume.TypeID,
			EncryptionKeyID: volume.EncryptionKeyID,
		}
		if parent, found := s.backups[backup.ParentID]; found {
			parent.DependentBackups++
			s.backups[parent.ID] = parent
		}
	}
	backup.State = state
	backup.UpdatedAt = now
	s.backups[backupID] = backup
	return nil
}

// RestoreVolumeCreationError reports a new restore target that no backend accepted.
type RestoreVolumeCreationError struct {
	VolumeID string
	BackupID string
}

func (e RestoreVolumeCreationError) Error() string {
	return "Invalid volume: Error while creating volume " + e.VolumeID +
		" for restoring backup " + e.BackupID + "."
}

// RestoreBackup restores into an available volume, or into a new volume when volumeID is empty.
func (s *Service) RestoreBackup(
	projectID, userID, backupID, volumeID string, name *string, requestID ...string,
) (domain.Restore, error) {
	return s.restoreBackup(false, projectID, userID, backupID, volumeID, name, requestID)
}

func (s *Service) RestoreBackupAsAdmin(
	projectID, userID, backupID, volumeID string, name *string, requestID ...string,
) (domain.Restore, error) {
	return s.restoreBackup(true, projectID, userID, backupID, volumeID, name, requestID)
}

func (s *Service) restoreBackup(
	admin bool, projectID, userID, backupID, volumeID string, name *string, requestID []string,
) (domain.Restore, error) {
	defaultTypeID := s.projectDefaultTypeID(projectID)

	s.mu.Lock()
	defer s.mu.Unlock()

	backup, ok := s.readableBackup(projectID, admin, backupID)
	if !ok {
		return domain.Restore{}, ErrBackupNotFound
	}
	if backup.State != domain.StateAvailable {
		return domain.Restore{}, ErrBackupStateConflict
	}
	var volume domain.Volume
	if volumeID == "" {
		volumeName := restoreVolumeNamePrefix + backupID
		if name != nil {
			volumeName = *name
		}
		creator := owner{projectID: projectID, userID: userID, requestID: strings.Join(requestID, "")}
		created, err := s.createVolume(creator, volumeName, restoreVolumeDescription, backup.Size, nil,
			volumeSource{typeID: defaultTypeID})
		if err != nil {
			return domain.Restore{}, err
		}
		volume = s.volumes[created.ID]
		volume.Name = domain.NullableText{Value: volumeName, Valid: true}
		s.volumes[volume.ID] = volume
		if volume.Unscheduled {
			return domain.Restore{}, RestoreVolumeCreationError{VolumeID: volume.ID, BackupID: backupID}
		}
		delete(s.creations, volume.ID)
		volume.State = domain.StateAvailable
	} else {
		volume, ok = s.readableVolume(projectID, admin, volumeID)
		if !ok {
			return domain.Restore{}, ErrVolumeNotFound
		}
	}
	if volume.State != domain.StateAvailable {
		return domain.Restore{}, ErrRestoreVolumeState
	}
	if backup.Size > volume.Size {
		return domain.Restore{}, backupRefusal{ErrRestoreVolumeTooSmall, "Invalid volume: volume size " +
			strconv.Itoa(volume.Size) + " is too small to restore backup of size " + strconv.Itoa(backup.Size) + "."}
	}
	if !s.backupServiceEnabledLocked(backup.AvailabilityZone) {
		if volumeID == "" {
			s.volumes[volume.ID] = volume
		}
		return domain.Restore{}, ErrNoBackupService
	}
	backup.State = domain.StateRestoring
	backup.PendingRestores = append(slices.Clone(backup.PendingRestores), volume.ID)
	s.origins[backupID] = messageOrigin{projectID, strings.Join(requestID, "")}
	backup.RestoreVolumeID = volume.ID
	backup.UpdatedAt = s.now().UTC()
	s.backups[backupID] = backup
	s.updateState(volume, domain.StateRestoringBackup)
	restore := domain.Restore{BackupID: backupID, VolumeID: volume.ID, VolumeName: volume.Name}
	if s.completesOperations {
		return restore, s.finishBackupRestoreLocked(backupID, false)
	}
	return restore, nil
}

// FinishBackupRestore applies the pending restore outcome to the target volume.
func (s *Service) FinishBackupRestore(backupID string, failed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.finishBackupRestoreLocked(backupID, failed)
}

// finishBackupRestoreLocked finishes the oldest pending restore whose volume exists.
func (s *Service) finishBackupRestoreLocked(backupID string, failed bool) error {
	backup, ok := s.backups[backupID]
	if !ok {
		return ErrBackupNotFound
	}
	next := slices.IndexFunc(backup.PendingRestores, func(volumeID string) bool {
		_, found := s.volumes[volumeID]
		return found
	})
	if next < 0 {
		return ErrBackupRestoreNotPending
	}
	s.finishRestoreLocked(backup, s.volumes[backup.PendingRestores[next]], failed)
	return nil
}

// finishRestoreLocked overwrites whatever status an administrator gave the volume
// and the backup in the meantime.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/backup/manager.py#L726-L762
func (s *Service) finishRestoreLocked(backup domain.Backup, volume domain.Volume, failed bool) {
	backupID := backup.ID
	delete(s.creations, volume.ID) // A volume made from the backup is complete too.
	pending := slices.Index(backup.PendingRestores, volume.ID)
	backup.PendingRestores = slices.Delete(slices.Clone(backup.PendingRestores), pending, pending+1)
	mismatched := backup.Source.EncryptionKeyID != "" &&
		EffectiveVolumeTypeID(volume.TypeID) != EffectiveVolumeTypeID(backup.Source.TypeID)
	failed = failed || mismatched
	if failed {
		s.updateState(volume, domain.StateErrorRestoring)
		s.recordFailureLocked(backupID, backup.ProjectID, messageBackupResource, backupID,
			messageRestoreAction, messageRestoreFailed)
	} else {
		s.updateState(restoreSource(volume, backup), domain.StateAvailable)
	}
	if len(backup.PendingRestores) == 0 {
		delete(s.origins, backupID)
	}
	backup.State = domain.StateAvailable
	backup.UpdatedAt = s.now().UTC()
	s.backups[backupID] = backup
}

func restoreSource(volume domain.Volume, backup domain.Backup) domain.Volume {
	source := backup.Source
	volume.EncryptionKeyID = source.EncryptionKeyID
	if source.Name.Valid && source.Name.Value != "" &&
		(volume.Name.Value == "" || strings.HasPrefix(volume.Name.Value, restoreVolumeNamePrefix)) {
		volume.Name = source.Name
		volume.Description = source.Description
	}
	volume.Metadata = maps.Clone(volume.Metadata)
	if len(source.Metadata) > 0 {
		volume.Metadata = maps.Clone(source.Metadata)
	}
	if len(source.ImageMetadata) > 0 {
		volume.ImageMetadata = maps.Clone(source.ImageMetadata)
		volume.Bootable = true
	}
	if backup.VolumeID != volume.ID || (volume.Metadata[restoredBackupMetadataKey] != "" &&
		volume.Metadata[restoredBackupMetadataKey] != backup.ID) {
		if volume.Metadata == nil {
			volume.Metadata = map[string]string{}
		}
		volume.Metadata[restoredBackupMetadataKey] = backup.ID
	}
	return volume
}

func cloneBackup(backup domain.Backup) domain.Backup {
	backup.Source.Metadata = maps.Clone(backup.Source.Metadata)
	backup.Metadata = maps.Clone(backup.Metadata)
	return backup
}
