package volume

import (
	"errors"
	"maps"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	AttachStatusDetached = "detached"
	stateDeleting        = "deleting"
	stateMaintenance     = "maintenance"
	stateUploading       = "uploading"
)

var (
	ErrResetInUseWithoutAttachments = errors.New(
		"Cannot reset-state to in-use because volume does not have any attachments.")
	ErrForceDeleteVolumeConflict = errors.New("Volume  must not be migrating, attached, belong to a group, " +
		"have snapshots, awaiting a transfer, or be disassociated from snapshots after volume transfer.")
	ErrCascadeSnapshotUpdate = errors.New("Failed to update snapshot.")
	ErrDetachInMaintenance   = stateError("The volume cannot be detached in maintenance mode.")
)

// ResetStateError reports a status Cinder's reset refuses to set.
type ResetStateError struct {
	State string
}

func (e ResetStateError) Error() string {
	return "Cannot reset-state to " + e.State
}

// VolumeStatusReset holds lowercased reset values; an empty field is not changed.
type VolumeStatusReset struct {
	Status          string
	AttachStatus    string
	MigrationStatus string
}

// ResetVolumeStatus writes the requested status and, for a detached
// attach status, removes the volume's attachment.
func (s *Service) ResetVolumeStatus(projectID, volumeID string, reset VolumeStatusReset) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	if reset.Status == stateDeleting {
		return ResetStateError{State: reset.Status}
	}
	if reset.Status == string(domain.StateInUse) && !volume.Attached() {
		return ErrResetInUseWithoutAttachments
	}
	if reset.Status != "" {
		volume.State = domain.State(reset.Status)
	}
	switch reset.MigrationStatus {
	case "":
	case "none":
		volume.MigrationStatus = ""
	default:
		volume.MigrationStatus = reset.MigrationStatus
	}
	volume.UpdatedAt = s.now().UTC()
	if reset.AttachStatus == AttachStatusDetached {
		if volume.Attached() {
			s.orphanAttachmentsLocked(volume)
			s.detachAllLocked(&volume)
			if volume.State != stateUploading {
				volume.State = domain.StateAvailable
			}
		}
		if _, found := volume.AdminMetadata[AttachedModeAdminMetadataKey]; found {
			volume.AdminMetadata = maps.Clone(volume.AdminMetadata)
			delete(volume.AdminMetadata, AttachedModeAdminMetadataKey)
		}
	}
	s.volumes[volumeID] = volume
	return nil
}

func (s *Service) orphanAttachmentsLocked(volume domain.Volume) {
	for _, attachment := range volume.Attachments {
		if attachment.Compute() {
			s.orphaned = append(s.orphaned, guestView(attachment))
		}
	}
}

func (s *Service) OrphanedAttachments(serverID string) []domain.Attachment {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var orphaned []domain.Attachment
	for _, attachment := range s.orphaned {
		if attachment.ServerID == serverID {
			orphaned = append(orphaned, attachment)
		}
	}
	return orphaned
}

// ForceDetachVolume terminates the connection and detaches the volume as
// Cinder's os-force_detach does for an administrator.
func (s *Service) ForceDetachVolume(projectID, volumeID, attachmentID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	if err := attachmentDeletionRefusal(volume); err != nil {
		return err
	}
	if volume.State == domain.StateAttaching {
		s.updateState(volume, settledState(volume))
		volume = s.volumes[volumeID]
	}
	if attachmentID != "" {
		owner, found := s.volumes[s.attachmentVolumes[attachmentID]]
		if !found {
			return ComputeAttachmentError{}
		}
		if owner.ID != volume.ID {
			return ErrMismatchedAttachment
		}
	}
	if volume.State == stateMaintenance {
		return ErrDetachInMaintenance
	}
	if !volume.Attached() {
		s.updateState(volume, domain.StateAvailable)
		return nil
	}
	s.removeAttachment(volume, volume.Attachments[0].ID)
	return nil
}

// ForceDeleteVolume deletes a volume in any status unless it is attached
// or, without cascade, has snapshots.
func (s *Service) ForceDeleteVolume(projectID, volumeID string, cascade bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	if s.frozenLocked(volume.Unscheduled) {
		return ErrBackendFrozen
	}
	var snapshotIDs []string
	var grouped []domain.Snapshot
	for id, snapshot := range s.snapshots {
		if snapshot.VolumeID == volumeID {
			if snapshot.GroupSnapshotID != "" {
				grouped = append(grouped, snapshot)
			}
			snapshotIDs = append(snapshotIDs, id)
		}
	}
	attached := s.hasAttachedStatus(volume)
	if attached || volume.GroupID != "" || !migrationSettled(volume) || (!cascade && len(snapshotIDs) > 0) {
		return ErrForceDeleteVolumeConflict
	}
	if len(grouped) > 0 {
		s.startCascadeLocked(snapshotIDs, slices.MinFunc(grouped, compareSnapshotAge))
		s.updateState(volume, domain.StateErrorDeleting)
		return ErrCascadeSnapshotUpdate
	}
	for _, id := range snapshotIDs {
		delete(s.snapshots, id)
		delete(s.unavailableSnapshotDetails, id)
	}
	for id, transfer := range s.transfers {
		if transfer.VolumeID == volumeID {
			delete(s.transfers, id)
		}
	}
	s.detachAllLocked(&volume)
	delete(s.volumes, volumeID)
	delete(s.extensions, volumeID)
	delete(s.reimages, volumeID)
	s.unavailableDetails.Delete(volumeID)
	delete(s.staleDetails, volumeID)
	return nil
}

// ResetSnapshotStatus writes a lowercased snapshot status without a transition check.
func (s *Service) ResetSnapshotStatus(projectID, snapshotID, status string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot, ok := s.ownedSnapshot(projectID, snapshotID)
	if !ok {
		return ErrSnapshotNotFound
	}
	snapshot.State = domain.State(status)
	snapshot.UpdatedAt = s.now().UTC()
	s.snapshots[snapshotID] = snapshot
	return nil
}

// ForceDeleteSnapshot deletes a snapshot in any status.
func (s *Service) ForceDeleteSnapshot(projectID, snapshotID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot, ok := s.ownedSnapshot(projectID, snapshotID)
	if !ok {
		return ErrSnapshotNotFound
	}
	if s.frozenLocked(s.volumes[snapshot.VolumeID].Unscheduled) {
		return ErrBackendFrozen
	}
	if snapshot.GroupSnapshotID != "" {
		return ErrSnapshotInGroup
	}
	delete(s.snapshots, snapshotID)
	delete(s.unavailableSnapshotDetails, snapshotID)
	return nil
}

// ResetBackupStatus writes a lowercased backup status without a transition check.
func (s *Service) ResetBackupStatus(projectID, backupID, status string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	backup, ok := s.ownedBackup(projectID, backupID)
	if !ok {
		return ErrBackupNotFound
	}
	if !s.backupServiceEnabledLocked(backup.AvailabilityZone) {
		return ErrNoBackupService
	}
	if !strings.HasPrefix(BackupDriverName, backup.Service) {
		return nil
	}
	backup.State = domain.State(status)
	backup.UpdatedAt = s.now().UTC()
	s.backups[backupID] = backup
	return nil
}

// ForceDeleteBackup deletes a backup in any status unless the requester's
// project holds an incremental backup of it.
func (s *Service) ForceDeleteBackup(requesterProjectID, projectID, backupID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	backup, ok := s.ownedBackup(projectID, backupID)
	if !ok {
		return ErrBackupNotFound
	}
	for _, other := range s.backups {
		if other.ParentID == backupID && other.ProjectID == requesterProjectID {
			return ErrBackupHasDependents
		}
	}
	if !s.backupServiceEnabledLocked(backup.AvailabilityZone) {
		return ErrNoBackupService
	}
	if parent, found := s.backups[backup.ParentID]; found && parent.DependentBackups > 0 {
		parent.DependentBackups--
		s.backups[parent.ID] = parent
	}
	delete(s.backups, backupID)
	return nil
}
