package volume

import (
	"errors"
	"maps"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var ErrRetypeConflict = errors.New("Invalid volume: Retype needs volume to be in available or in-use " +
	"state, not be part of an active migration or a consistency group, requested type has to be different " +
	"that the one from the volume, and for in-use volumes front-end qos specs cannot change.")

// Retype completes immediately and keeps the current type when the backend
// cannot host the new one.
func (s *Service) Retype(projectID, volumeID, selector string, onDemand bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	volumeType, ok := s.findVolumeType(selector)
	if !ok {
		return ErrVolumeTypeNotFound
	}
	if err := s.checkTypeSizeLocked(volumeType.ID, volume.Size); err != nil {
		return err
	}
	if err := s.checkRetypeQuotaLocked(volume, volumeType.Name); err != nil {
		return err
	}
	switch {
	case volume.State != domain.StateAvailable && volume.State != domain.StateInUse,
		volume.GroupID != "", !migrationSettled(volume),
		EffectiveVolumeTypeID(volume.TypeID) == volumeType.ID,
		volume.State == domain.StateInUse && !s.retypeQoSAllowsLocked(volume.TypeID, volumeType.ID):
		return ErrRetypeConflict
	}
	if s.scheduleFailureLocked(volumeType.ID, 0) != "" {
		return nil
	}
	if !s.retypeEncryptionLocked(&volume, volumeType.ID, onDemand) {
		return nil
	}
	volume.TypeID = volumeType.ID
	volume.UpdatedAt = s.now().UTC()
	s.volumes[volumeID] = volume
	return nil
}

// retypeEncryptionLocked reports whether the retype takes effect. A change of
// encryption needs a migration, which otherwise fails after the request was accepted.
// Nova refuses to swap an attached volume when either side uses LUKS.
func (s *Service) retypeEncryptionLocked(volume *domain.Volume, typeID string, onDemand bool) bool {
	s.typesMu.RLock()
	differs := s.encryptionDiffersLocked(volume.TypeID, typeID)
	currentLUKS := isLUKS(s.typeEncryptions[EffectiveVolumeTypeID(volume.TypeID)].Provider)
	targetLUKS := isLUKS(s.typeEncryptions[typeID].Provider)
	s.typesMu.RUnlock()
	if !differs {
		return true
	}
	if !onDemand {
		return false
	}
	for _, snapshot := range s.snapshots {
		if snapshot.VolumeID == volume.ID {
			return false
		}
	}
	keyID, err := s.newVolumeEncryptionKeyID(typeID)
	if err != nil {
		return false
	}
	if volume.State == domain.StateInUse {
		if volume.EncryptionKeyID != "" && currentLUKS || keyID != "" && targetLUKS {
			return false
		}
		if volume.Attachment.ConnectionInfo != nil {
			volume.Attachment.ConnectionInfo = maps.Clone(volume.Attachment.ConnectionInfo)
			volume.Attachment.ConnectionInfo["encrypted"] = keyID != ""
		}
	}
	volume.EncryptionKeyID = keyID
	return true
}

func isLUKS(provider string) bool {
	switch provider {
	case "luks", "nova.volume.encryptors.luks.LuksEncryptor", "os_brick.encryptors.luks.LuksEncryptor":
		return true
	}
	return false
}
