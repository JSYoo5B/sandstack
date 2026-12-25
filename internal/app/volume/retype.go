package volume

import (
	"errors"
	"maps"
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

// Retype completes immediately and keeps the current type when the backend
// cannot host the new one.
var ErrRetypeQuotaUsage = errors.New("Failed to update quota usage while retyping volume.")

func (s *Service) Retype(
	projectID, volumeID, selector string, onDemand, admin bool, authorizeMultiattach func() error,
) error {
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
	multiattach := isMultiattachSpecs(volumeType.ExtraSpecs)
	if volume.Multiattach != multiattach {
		if volume.State != domain.StateAvailable {
			return MultiattachRetypeError{State: volume.State}
		}
		if multiattach && authorizeMultiattach != nil {
			if err := authorizeMultiattach(); err != nil {
				return err
			}
		}
	}
	if multiattach && s.encryptedType(volumeType.ID) {
		return ErrRetypeEncryptedMultiattach
	}
	viewer := TypeViewer{ProjectID: projectID, Admin: admin}
	if err := s.checkCreatedTypeAccess(viewer, volumeType.ID); err != nil {
		return err
	}
	if err := s.checkRetypeQuotaLocked(volume, volumeType.Name); err != nil {
		return err
	}
	if s.checkCreatedTypeAccess(viewer, volume.TypeID) != nil {
		return ErrRetypeQuotaUsage
	}
	switch {
	case volume.State != domain.StateAvailable && volume.State != domain.StateInUse,
		volume.GroupID != "", !migrationSettled(volume),
		EffectiveVolumeTypeID(volume.TypeID) == volumeType.ID,
		volume.State == domain.StateInUse && !s.retypeQoSAllowsLocked(volume.TypeID, volumeType.ID):
		return ErrRetypeConflict
	}
	volume.Multiattach = multiattach
	s.volumes[volumeID] = volume
	if s.scheduleFailureLocked(volumeType.ID, 0) != "" {
		return nil
	}
	// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L1991-L1996
	if zones, limited := s.typeAvailabilityZones(volumeType.ID); limited &&
		!slices.Contains(zones, StandardAvailabilityZone) {
		return nil
	}
	if !s.retypeEncryptionLocked(&volume, volumeType.ID, onDemand) {
		s.volumes[volumeID] = volume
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
// A migration that starts leaves its outcome in the volume's migration status.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2545-L2604
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2748-L2757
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
	volume.MigrationStatus = "error"
	keyID, err := s.newVolumeEncryptionKeyID(typeID)
	if err != nil {
		return false
	}
	if volume.State == domain.StateInUse {
		// Cinder asks Nova to swap the volume of every attachment, and Nova
		// refuses a host or a server on which it did not attach the volume.
		//
		// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2464-L2478
		if slices.ContainsFunc(volume.Attachments, func(a domain.Attachment) bool { return !a.Compute() }) {
			return false
		}
		if volume.EncryptionKeyID != "" && currentLUKS || keyID != "" && targetLUKS {
			return false
		}
		for _, attachment := range volume.Attachments {
			if attachment.ConnectionInfo != nil {
				attachment.ConnectionInfo = maps.Clone(attachment.ConnectionInfo)
				attachment.ConnectionInfo["encrypted"] = keyID != ""
				volume.PutAttachment(attachment)
			}
		}
	}
	volume.EncryptionKeyID = keyID
	volume.MigrationStatus = "success"
	return true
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
