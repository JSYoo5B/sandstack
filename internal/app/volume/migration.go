package volume

import (
	"errors"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	// VolumeServiceHost is the backend of the single emulated volume service.
	VolumeServiceHost = "sandstack@sandstack"
	// VolumeHost is the pool that hosts every volume.
	VolumeHost = VolumeServiceHost + "#sandstack"
)

const (
	migrationStarting = "starting"
	// migrationRunning marks a retype that waits for the servers.
	migrationRunning = "migrating"
)

var ErrMigrationConflict = errors.New("the volume cannot be migrated to the destination")

type MigrationHostError struct {
	Name string
}

func (e MigrationHostError) Error() string {
	return "Invalid host: No available service named '" + e.Name + "'"
}

type MigrationRequest struct {
	Host       string
	Cluster    string
	LockVolume bool
}

// StartMigration marks a migration to another pool of the single volume
// service as starting until FinishMigration applies its outcome.
func (s *Service) StartMigration(projectID, volumeID string, request MigrationRequest) error {
	if err := s.startMigration(projectID, volumeID, request); err != nil || !s.completesOperations {
		return err
	}
	return s.completeMigration(volumeID, false)
}

func (s *Service) startMigration(projectID, volumeID string, request MigrationRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, volumeID)
	switch {
	case !ok:
		return ErrVolumeNotFound
	case request.Cluster != "":
		return MigrationHostError{Name: request.Cluster}
	case !s.volumeBackendActive(), strings.SplitN(request.Host, "#", 2)[0] != VolumeServiceHost:
		return MigrationHostError{Name: request.Host}
	}
	if !s.migratableLocked(volume) || request.Host == VolumeHost {
		return ErrMigrationConflict
	}
	volume.PreviousState = volume.State
	volume.MigrationStatus = migrationStarting
	state := volume.State
	if request.LockVolume && state == domain.StateAvailable {
		state = domain.StateMaintenance
	}
	s.migrations[volumeID] = ""
	if state == domain.StateMaintenance {
		s.migrations[volumeID] = volume.PreviousState
	}
	s.updateState(volume, state)
	return nil
}

// FinishMigration applies one outcome to a starting migration. A completed one
// still fails when an attached server refuses the volume.
func (s *Service) FinishMigration(volumeID string, failed bool) error {
	return s.completeMigration(volumeID, failed)
}

// finishMigrationLocked overwrites what an administrator set meanwhile. Only a
// volume that the request locked gets a status back.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2706-L2757
func (s *Service) finishMigrationLocked(volumeID string, failed bool) error {
	volume, ok := s.volumes[volumeID]
	if !ok {
		return ErrVolumeNotFound
	}
	previous, pending := s.migrations[volumeID]
	if !pending && volume.MigrationStatus != migrationStarting {
		return ErrVolumeStateConflict
	}
	delete(s.migrations, volumeID)
	volume.MigrationStatus = "success"
	if failed {
		volume.MigrationStatus = "error"
	}
	volume = s.renewMigratedAttachmentsLocked(volume, failed)
	state := volume.State
	switch {
	case previous != "":
		state = previous
	case !pending && state == domain.StateMaintenance:
		state = volume.PreviousState
	}
	s.updateState(volume, state)
	return nil
}

func (s *Service) migratableLocked(volume domain.Volume) bool {
	if volume.State != domain.StateAvailable && volume.State != domain.StateInUse {
		return false
	}
	if !migrationSettled(volume) || volume.GroupID != "" {
		return false
	}
	for _, snapshot := range s.snapshots {
		if snapshot.VolumeID == volume.ID {
			return false
		}
	}
	return true
}

func migrationSettled(volume domain.Volume) bool {
	switch volume.MigrationStatus {
	case "", stateDeleting, "error", "success":
		return true
	}
	return false
}
