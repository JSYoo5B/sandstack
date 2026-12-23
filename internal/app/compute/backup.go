package compute

import (
	"errors"
	"maps"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	backupImageType  = "backup"
	backupTypeKey    = "backup_type"
	imageTypeKey     = "image_type"
	restoreOperation = "restore"
)

var ErrBackupVolumeBacked = errors.New("Backup is not supported for volume-backed instances.")

// BackupSpec is a createBackup request.
type BackupSpec struct {
	Name     string
	Type     string
	Rotation int
	Metadata map[string]string
	Quota    bool
}

// Backup creates a backup image of the server and rotates older backups of the
// same type. It ignores the server lock.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3538-L3581
func (s *Servers) Backup(request ActionRequest, serverID string, spec BackupSpec) (string, error) {
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.find(request.ProjectID, serverID)
	if !ok {
		return "", ErrServerNotFound
	}
	if _, ok := s.compute.metadataQuota(request.actorProject(), request.UserID, len(spec.Metadata)); spec.Quota && !ok {
		return "", ErrImageMetadataQuota
	}
	server := &record.server
	if err := checkInstanceState(domain.ActionCreateBackup, *server,
		domain.StatusActive, domain.StatusShutoff, domain.StatusPaused, domain.StatusSuspended); err != nil {
		return "", err
	}
	if server.LaunchedAt.IsZero() {
		return "", &UnqualifiedStateError{ServerID: serverID}
	}
	if server.BootVolume != nil {
		return "", ErrBackupVolumeBacked
	}

	imageMeta := s.snapshotImageMeta(request.ProjectID, *server)
	properties := map[string]string{imageTypeKey: backupImageType}
	maps.Copy(properties, spec.Metadata)
	properties[backupTypeKey] = spec.Type
	image, err := s.createSnapshotImage(request, *server, spec.Name, imageMeta, properties)
	if err != nil {
		return "", err
	}
	server.TaskState = domain.TaskImageBackup
	server.UpdatedAt = s.compute.now().UTC()
	s.compute.recordAction(record, request, domain.ActionCreateBackup)

	// Nova rotates while the upload still runs, so rotation can remove the new image.
	_ = s.images.RotateBackups(request.actorProject(), serverID, spec.Type, spec.Rotation)
	if _, err := s.images.Get(request.ProjectID, image.ID); err != nil {
		server.TaskState = ""
		return image.ID, nil
	}
	if s.compute.holdImages {
		server.PendingImageID = image.ID
		return image.ID, nil
	}
	s.completeImage(server, image.ID, imageMeta.ContainerFormat)
	return image.ID, nil
}

// Restore refuses every server, because SandStack deletes servers at once and
// never holds one in the soft-deleted state.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2825-L2827
func (s *Service) Restore(request ActionRequest, serverID string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()

	record, ok := s.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	if err := request.checkLock(record.server); err != nil {
		return err
	}
	return checkInstanceState(restoreOperation, record.server)
}
