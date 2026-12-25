package compute

import (
	"errors"
	"maps"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	backupImageType = "backup"
	backupTypeKey   = "backup_type"
	imageTypeKey    = "image_type"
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

// backupRotation is the rotation that a held backup runs after its upload.
type backupRotation struct {
	imageID, projectID, backupType string
	admin                          bool
	keep                           int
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
	template := snapshotTemplate(request, *server, spec.Name, imageMeta, properties)
	template.ContainerFormat, template.DiskFormat = imageMeta.ContainerFormat, imageMeta.DiskFormat
	image, err := s.queueSnapshot(request, template)
	if err != nil {
		return "", err
	}
	server.TaskState = domain.TaskImageBackup
	server.UpdatedAt = s.compute.now().UTC()
	s.compute.recordAction(record, request, domain.ActionCreateBackup)

	record.rotation = &backupRotation{
		imageID: image.ID, projectID: request.actorProject(), backupType: spec.Type,
		admin: request.Admin, keep: spec.Rotation,
	}
	if s.compute.holdImages {
		server.PendingImageID = image.ID
		record.actions[len(record.actions)-1].Events = nil
		return image.ID, nil
	}
	switch {
	case record.guestGone:
		s.loseImage(record, image.ID)
	case s.failUnquiesced(record, image.ID, imageMeta):
		return image.ID, nil
	default:
		s.completeImage(server, image.ID, imageMeta.ContainerFormat)
	}
	s.rotateBackups(record, image.ID)
	return image.ID, nil
}

// rotateBackups runs the rotation of an uploaded backup.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4579-L4587
func (s *Servers) rotateBackups(record *serverRecord, imageID string) {
	rotation := record.rotation
	record.rotation = nil
	if rotation == nil || rotation.imageID != imageID {
		return
	}
	s.images.RotateBackups(rotation.projectID, rotation.admin, record.server.ID, rotation.backupType, rotation.keep)
}
