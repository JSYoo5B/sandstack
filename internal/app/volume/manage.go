package volume

import (
	"errors"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrVolumeAlreadyManaged = errors.New("Unable to manage existing volume. The volume is already managed")
	ErrManagedTypeEncrypted = errors.New("Managing to an encrypted volume type is not supported.")
)

type ManageTypeNotFoundError struct{ Selector string }

func (e ManageTypeNotFoundError) Error() string {
	return "Cannot find requested '" + e.Selector + "' volume type"
}

const backendVolumePrefix = "volume-"

func (s *Service) CheckManageVolume(projectID, typeSelector, sourceName string) error {
	var typeID string
	if typeSelector != "" {
		s.typesMu.RLock()
		volumeType, ok := s.volumeTypeByNameOrIDLocked(typeSelector)
		s.typesMu.RUnlock()
		if !ok {
			return ManageTypeNotFoundError{Selector: typeSelector}
		}
		typeID = volumeType.ID
	}
	if id, ok := strings.CutPrefix(sourceName, backendVolumePrefix); ok {
		if _, managed := s.VolumeProject(id); managed {
			return ErrVolumeAlreadyManaged
		}
	}
	if typeID == "" {
		typeID = EffectiveVolumeTypeID(s.projectDefaultTypeID(projectID))
	}
	if _, encrypted, err := s.TypeEncryption(typeID); err == nil && encrypted {
		return ErrManagedTypeEncrypted
	}
	return nil
}

func (s *Service) ManagedVolumeService(host, cluster string) (BlockService, error) {
	if cluster != "" {
		return BlockService{}, ErrBlockServiceNotFound
	}
	backend, _, _ := strings.Cut(host, "#")
	return s.FindBlockService(backend, VolumeServiceTopic)
}

func VolumeMigrating(volume domain.Volume) bool {
	switch volume.MigrationStatus {
	case "", "deleting", "error", "success":
		return false
	}
	return true
}
