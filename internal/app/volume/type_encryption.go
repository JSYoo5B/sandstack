package volume

import (
	"errors"
	"math"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrTypeEncryptionNotFound = errors.New("the volume type has no encryption")
	ErrTypeEncryptionExists   = errors.New("the volume type already has encryption")
	ErrTypeEncryptionKeySize  = errors.New("the encryption key size does not fit the database column")
)

// TypeEncryptionChange holds the encryption fields named by a request.
type TypeEncryptionChange struct {
	Provider        *string
	ControlLocation *string
	SetCipher       bool
	Cipher          *string
	SetKeySize      bool
	KeySize         *int64
}

func (s *Service) TypeEncryption(typeID string) (domain.TypeEncryption, bool, error) {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	if s.typeIndexLocked(typeID) < 0 {
		return domain.TypeEncryption{}, false, ErrVolumeTypeNotFound
	}
	encryption, ok := s.typeEncryptions[typeID]
	return cloneTypeEncryption(encryption), ok, nil
}

// CreateTypeEncryption checks volume usage before it looks the type up, as Cinder does.
func (s *Service) CreateTypeEncryption(typeID string, change TypeEncryptionChange) (domain.TypeEncryption, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	switch {
	case s.typeInUseLocked(typeID):
		return domain.TypeEncryption{}, ErrVolumeTypeInUse
	case s.typeIndexLocked(typeID) < 0:
		return domain.TypeEncryption{}, ErrVolumeTypeNotFound
	}
	if _, ok := s.typeEncryptions[typeID]; ok {
		return domain.TypeEncryption{}, ErrTypeEncryptionExists
	}
	encryption := domain.TypeEncryption{VolumeTypeID: typeID, CreatedAt: s.now().UTC()}
	if err := applyTypeEncryption(&encryption, change); err != nil {
		return domain.TypeEncryption{}, err
	}
	id, err := s.allocateTypeIDLocked()
	if err != nil {
		return domain.TypeEncryption{}, err
	}
	encryption.ID = id
	s.typeEncryptions[typeID] = encryption
	return cloneTypeEncryption(encryption), nil
}

// CheckTypeEncryptionChangeable reports a missing type before a type in use.
func (s *Service) CheckTypeEncryptionChangeable(typeID string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	return s.typeEncryptionChangeableLocked(typeID)
}

func (s *Service) typeEncryptionChangeableLocked(typeID string) error {
	switch {
	case s.typeIndexLocked(typeID) < 0:
		return ErrVolumeTypeNotFound
	case s.typeInUseLocked(typeID):
		return ErrVolumeTypeInUse
	}
	return nil
}

func (s *Service) UpdateTypeEncryption(typeID string, change TypeEncryptionChange) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	if err := s.typeEncryptionChangeableLocked(typeID); err != nil {
		return err
	}
	encryption, ok := s.typeEncryptions[typeID]
	if err := applyTypeEncryption(&encryption, change); err != nil {
		return err
	}
	if !ok {
		return ErrTypeEncryptionNotFound
	}
	encryption.UpdatedAt = s.now().UTC()
	s.typeEncryptions[typeID] = encryption
	return nil
}

func (s *Service) DeleteTypeEncryption(typeID string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	if s.typeInUseLocked(typeID) {
		return ErrVolumeTypeInUse
	}
	if _, ok := s.typeEncryptions[typeID]; !ok {
		return ErrTypeEncryptionNotFound
	}
	delete(s.typeEncryptions, typeID)
	return nil
}

func applyTypeEncryption(encryption *domain.TypeEncryption, change TypeEncryptionChange) error {
	if change.SetKeySize {
		encryption.KeySize = nil
		if change.KeySize != nil {
			if *change.KeySize < math.MinInt32 || *change.KeySize > math.MaxInt32 {
				return ErrTypeEncryptionKeySize
			}
			size := int(*change.KeySize)
			encryption.KeySize = &size
		}
	}
	if change.SetCipher {
		encryption.Cipher = change.Cipher
	}
	if change.Provider != nil {
		encryption.Provider = *change.Provider
	}
	if change.ControlLocation != nil {
		encryption.ControlLocation = *change.ControlLocation
	}
	return nil
}

func cloneTypeEncryption(encryption domain.TypeEncryption) domain.TypeEncryption {
	if encryption.Cipher != nil {
		cipher := *encryption.Cipher
		encryption.Cipher = &cipher
	}
	if encryption.KeySize != nil {
		size := *encryption.KeySize
		encryption.KeySize = &size
	}
	return encryption
}
