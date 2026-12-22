package volume

import (
	"errors"
	"reflect"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// FixedEncryptionKeyID is the only key ID Cinder's ConfKeyManager yields.
const FixedEncryptionKeyID = "00000000-0000-0000-0000-000000000000"

var ErrEncryptedMultiattach = errors.New("Invalid volume: Multiattach cannot be used with encrypted volumes.")

// EncryptionTypeMismatchError names a requested type whose encryption differs from the source's.
type EncryptionTypeMismatchError struct {
	TypeID     string
	FromVolume bool
}

func (e EncryptionTypeMismatchError) Error() string {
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

// newVolumeEncryptionKeyID returns an empty ID for a type without encryption.
func (s *Service) newVolumeEncryptionKeyID(typeID string) (string, error) {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	effective := EffectiveVolumeTypeID(typeID)
	if _, encrypted := s.typeEncryptions[effective]; !encrypted {
		return "", nil
	}
	volumeType, _ := s.volumeTypeByIDLocked(effective)
	if value := volumeType.ExtraSpecs["multiattach"]; value.Valid && value.Value == "<is> True" {
		return "", ErrEncryptedMultiattach
	}
	return FixedEncryptionKeyID, nil
}

func (s *Service) checkSourceEncryption(requestedTypeID, sourceTypeID string, fromVolume bool) error {
	if requestedTypeID == "" {
		return nil
	}
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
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
	if !reflect.DeepEqual(specs(requestedTypeID), specs(sourceTypeID)) {
		return EncryptionTypeMismatchError{TypeID: requestedTypeID, FromVolume: fromVolume}
	}
	return nil
}
