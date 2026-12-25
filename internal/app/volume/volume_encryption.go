package volume

import (
	"errors"
	"reflect"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// FixedEncryptionKeyID is the only key ID Cinder's ConfKeyManager yields.
const FixedEncryptionKeyID = "00000000-0000-0000-0000-000000000000"

var (
	ErrEncryptedMultiattach  = errors.New("Invalid volume: Multiattach cannot be used with encrypted volumes.")
	ErrInvalidEncryptionSpec = errors.New("Invalid encryption spec")
	ErrTransferEncrypted     = errors.New("transferring encrypted volume is not supported")

	ErrUnmanageEncrypted = errors.New("Unacceptable parameters.")

	ErrTransferEncryptedSnapshots = errors.New(
		"transferring an encrypted volume without its snapshots is not supported")
	ErrUploadEncryptedFormat = errors.New("An encrypted volume uploaded as an image must use " +
		"'raw' disk_format and 'bare' container_format, which are the defaults for these options.")
)

// SourceTypeMismatchError names a requested type that cannot hold the source's data.
type SourceTypeMismatchError struct {
	TypeID     string
	FromVolume bool
}

func (e SourceTypeMismatchError) Error() string {
	advice := "recommend omitting the type argument"
	if e.FromVolume {
		advice = "either match source volume, or omit type argument"
	}
	return "Invalid input received: Invalid volume_type provided: " + e.TypeID +
		" (requested type is not compatible; " + advice + ")."
}

type VolumeEncryption struct {
	ProjectID string
	KeyID     string
	Type      *domain.TypeEncryption
}

func (s *Service) VolumeEncryption(projectID, volumeID string) (VolumeEncryption, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return VolumeEncryption{}, ErrVolumeNotFound
	}
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	result := VolumeEncryption{ProjectID: volume.ProjectID, KeyID: volume.EncryptionKeyID}
	if encryption, found := s.typeEncryptions[EffectiveVolumeTypeID(volume.TypeID)]; found {
		encryption = cloneTypeEncryption(encryption)
		result.Type = &encryption
	}
	return result, nil
}

// UsesLUKS tells whether a volume is encrypted with a LUKS provider.
func (s *Service) UsesLUKS(volumeID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	volume := s.volumes[volumeID]
	return volume.EncryptionKeyID != "" && isLUKS(s.typeEncryptions[EffectiveVolumeTypeID(volume.TypeID)].Provider)
}

// newVolumeEncryptionKeyID returns an empty ID for a type without encryption.
func (s *Service) newVolumeEncryptionKeyID(typeID string) (string, error) {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	effective := EffectiveVolumeTypeID(typeID)
	encryption, encrypted := s.typeEncryptions[effective]
	switch {
	case !encrypted:
		return "", nil
	case encryption.Cipher == nil || *encryption.Cipher == "" || strings.HasPrefix(*encryption.Cipher, "-"):
		return "", ErrInvalidEncryptionSpec
	}
	volumeType, _ := s.volumeTypeByIDLocked(effective)
	if isMultiattachSpecs(volumeType.ExtraSpecs) {
		return "", ErrEncryptedMultiattach
	}
	return FixedEncryptionKeyID, nil
}

// checkSourceTypeLocked needs the service lock. Cinder accepts another backend's
// type while exactly one volume service is disabled.
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L166-L196
func (s *Service) checkSourceTypeLocked(requestedTypeID, sourceTypeID string, fromVolume bool) error {
	if requestedTypeID == "" || requestedTypeID == EffectiveVolumeTypeID(sourceTypeID) {
		return nil
	}
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	sameBackend := s.serviceStates[VolumeServiceTopic].disabled ||
		s.sameBackendNameLocked(requestedTypeID, sourceTypeID)
	if s.encryptionDiffersLocked(requestedTypeID, sourceTypeID) || !sameBackend {
		return SourceTypeMismatchError{TypeID: requestedTypeID, FromVolume: fromVolume}
	}
	return nil
}

func (s *Service) sameBackendNameLocked(typeID, otherTypeID string) bool {
	backendName := func(typeID string) string {
		volumeType, _ := s.volumeTypeByIDLocked(EffectiveVolumeTypeID(typeID))
		return volumeType.ExtraSpecs["volume_backend_name"].Value
	}
	name := backendName(typeID)
	return name != "" && name == backendName(otherTypeID)
}

func (s *Service) encryptionDiffersLocked(typeID, otherTypeID string) bool {
	specs := func(typeID string) *domain.TypeEncryption {
		encryption, ok := s.typeEncryptions[EffectiveVolumeTypeID(typeID)]
		if !ok {
			return nil
		}
		return &domain.TypeEncryption{
			Provider:        encryption.Provider,
			ControlLocation: encryption.ControlLocation,
			Cipher:          encryption.Cipher,
			KeySize:         encryption.KeySize,
		}
	}
	return !reflect.DeepEqual(specs(typeID), specs(otherTypeID))
}
