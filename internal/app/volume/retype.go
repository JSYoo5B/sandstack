package volume

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var ErrVolumeTypeUnchanged = errors.New("the requested volume type must differ from the current type")

// Retype completes immediately because the fixture types have equal extra specs.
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
	if err := s.checkRetypeQuotaLocked(volume, volumeType.Name); err != nil {
		return err
	}
	if volume.State != domain.StateAvailable && volume.State != domain.StateInUse {
		return ErrVolumeStateConflict
	}
	if EffectiveVolumeTypeID(volume.TypeID) == volumeType.ID {
		return ErrVolumeTypeUnchanged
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
func (s *Service) retypeEncryptionLocked(volume *domain.Volume, typeID string, onDemand bool) bool {
	s.typesMu.RLock()
	differs := s.encryptionDiffersLocked(volume.TypeID, typeID)
	s.typesMu.RUnlock()
	if !differs {
		return true
	}
	if !onDemand || volume.State != domain.StateAvailable {
		return false
	}
	for _, snapshot := range s.snapshots {
		if snapshot.VolumeID == volume.ID {
			return false
		}
	}
	keyID, err := s.newVolumeEncryptionKeyID(typeID)
	volume.EncryptionKeyID = keyID
	return err == nil
}
