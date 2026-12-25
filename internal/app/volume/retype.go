package volume

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var ErrRetypeConflict = errors.New("Invalid volume: Retype needs volume to be in available or in-use " +
	"state, not be part of an active migration or a consistency group, requested type has to be different " +
	"that the one from the volume, and for in-use volumes front-end qos specs cannot change.")

var ErrRetypeEncryptedMultiattach = errors.New("Invalid input received: Retype requested both encryption " +
	"and multi-attach, which is not supported.")

type MultiattachRetypeError struct {
	State domain.State
}

func (e MultiattachRetypeError) Error() string {
	return "Invalid input received: Invalid volume_type passed, retypes affecting multiattach are only " +
		"allowed on available volumes, the specified volume however currently has a status of: " +
		string(e.State) + "."
}

var ErrRetypeQuotaUsage = errors.New("Failed to update quota usage while retyping volume.")

// Retype completes immediately and keeps the current type when the backend
// cannot host the new one.
func (s *Service) Retype(
	projectID, volumeID, selector string, onDemand, admin bool, authorizeMultiattach func() error,
) error {
	swap, err := s.startRetype(projectID, volumeID, selector, onDemand, admin, authorizeMultiattach)
	if err != nil || swap == nil {
		return err
	}
	s.finishRetype(*swap, s.swapOnServers(swap.volume, swap.luks))
	return nil
}

// retypeSwap is a retype that waits for the servers of an attached volume.
type retypeSwap struct {
	volume domain.Volume
	typeID string
	keyID  string
	luks   bool
}

func (s *Service) startRetype(
	projectID, volumeID, selector string, onDemand, admin bool, authorizeMultiattach func() error,
) (*retypeSwap, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return nil, ErrVolumeNotFound
	}
	volumeType, ok := s.findVolumeType(selector)
	if !ok {
		return nil, ErrVolumeTypeNotFound
	}
	if err := s.checkTypeSizeLocked(volumeType.ID, volume.Size); err != nil {
		return nil, err
	}
	multiattach := isMultiattachSpecs(volumeType.ExtraSpecs)
	if volume.Multiattach != multiattach {
		if volume.State != domain.StateAvailable {
			return nil, MultiattachRetypeError{State: volume.State}
		}
		if multiattach && authorizeMultiattach != nil {
			if err := authorizeMultiattach(); err != nil {
				return nil, err
			}
		}
	}
	if multiattach && s.encryptedType(volumeType.ID) {
		return nil, ErrRetypeEncryptedMultiattach
	}
	viewer := TypeViewer{ProjectID: projectID, Admin: admin}
	if err := s.checkCreatedTypeAccess(viewer, volumeType.ID); err != nil {
		return nil, err
	}
	if err := s.checkRetypeQuotaLocked(volume, volumeType.Name); err != nil {
		return nil, err
	}
	if s.checkCreatedTypeAccess(viewer, volume.TypeID) != nil {
		return nil, ErrRetypeQuotaUsage
	}
	switch {
	case volume.State != domain.StateAvailable && volume.State != domain.StateInUse,
		volume.GroupID != "", !migrationSettled(volume),
		EffectiveVolumeTypeID(volume.TypeID) == volumeType.ID,
		volume.State == domain.StateInUse && !s.retypeQoSAllowsLocked(volume.TypeID, volumeType.ID):
		return nil, ErrRetypeConflict
	}
	volume.Multiattach = multiattach
	s.volumes[volumeID] = volume
	if s.scheduleFailureLocked(volumeType.ID, 0) != "" {
		return nil, nil
	}
	// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L1991-L1996
	if zones, limited := s.typeAvailabilityZones(volumeType.ID); limited &&
		!slices.Contains(zones, StandardAvailabilityZone) {
		return nil, nil
	}
	currentLUKS, targetLUKS, differs := s.encryptionChange(volume.TypeID, volumeType.ID)
	if !differs {
		s.applyRetypeLocked(volume, volumeType.ID)
		return nil, nil
	}
	if !onDemand || s.hasSnapshotsLocked(volumeID) {
		return nil, nil
	}
	volume.MigrationStatus = "error"
	keyID, err := s.newVolumeEncryptionKeyID(volumeType.ID)
	if err != nil {
		s.volumes[volumeID] = volume
		return nil, nil
	}
	if volume.State != domain.StateInUse {
		s.applyMigratedRetypeLocked(volume, volumeType.ID, keyID)
		return nil, nil
	}
	volume.State, volume.MigrationStatus = domain.StateRetyping, migrationRunning
	s.volumes[volumeID] = volume
	return &retypeSwap{
		volume: cloneVolume(volume), typeID: volumeType.ID, keyID: keyID,
		luks: volume.EncryptionKeyID != "" && currentLUKS || keyID != "" && targetLUKS,
	}, nil
}

// finishRetype keeps the type of a volume that a server refused to swap. It
// overwrites a status set meanwhile, and leaves a volume alone that was deleted or
// whose migration status was reset.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2602-L2604
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2748-L2757
func (s *Service) finishRetype(swap retypeSwap, swapped bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	volume, ok := s.volumes[swap.volume.ID]
	if !ok || volume.MigrationStatus != migrationRunning {
		return
	}
	volume.State, volume.MigrationStatus = settledState(volume), "error"
	if !swapped {
		s.volumes[volume.ID] = volume
		return
	}
	volume = s.renewMigratedAttachmentsLocked(volume, false)
	s.applyMigratedRetypeLocked(volume, swap.typeID, swap.keyID)
}

func (s *Service) applyMigratedRetypeLocked(volume domain.Volume, typeID, keyID string) {
	volume.EncryptionKeyID = keyID
	volume.MigrationStatus = "success"
	s.applyRetypeLocked(volume, typeID)
}

func (s *Service) applyRetypeLocked(volume domain.Volume, typeID string) {
	volume.TypeID = typeID
	volume.UpdatedAt = s.now().UTC()
	s.volumes[volume.ID] = volume
}

func (s *Service) hasSnapshotsLocked(volumeID string) bool {
	for _, snapshot := range s.snapshots {
		if snapshot.VolumeID == volumeID {
			return true
		}
	}
	return false
}

// encryptionChange reports whether the retype needs a migration to change the
// encryption, and which side uses LUKS.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2545-L2604
func (s *Service) encryptionChange(currentID, targetID string) (currentLUKS, targetLUKS, differs bool) {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	return isLUKS(s.typeEncryptions[EffectiveVolumeTypeID(currentID)].Provider),
		isLUKS(s.typeEncryptions[targetID].Provider),
		s.encryptionDiffersLocked(currentID, targetID)
}

func isLUKS(provider string) bool {
	switch provider {
	case "luks", "nova.volume.encryptors.luks.LuksEncryptor", "os_brick.encryptors.luks.LuksEncryptor":
		return true
	}
	return false
}

func (s *Service) encryptedType(typeID string) bool {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	_, encrypted := s.typeEncryptions[typeID]
	return encrypted
}
