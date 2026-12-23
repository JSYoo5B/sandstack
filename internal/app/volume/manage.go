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

// ManageTypeNotFoundError names a type that a manage request asked for.
type ManageTypeNotFoundError struct{ Selector string }

func (e ManageTypeNotFoundError) Error() string {
	return "Cannot find requested '" + e.Selector + "' volume type"
}

const backendVolumePrefix = "volume-"

// CheckManageVolume runs Cinder's checks on a manage request that precede its
// service lookup.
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

// ManagedVolumeService finds the volume service on a host or cluster, as
// Cinder does before it manages a volume or snapshot. SandStack has no
// clusters.
func (s *Service) ManagedVolumeService(host, cluster string) (BlockService, error) {
	if cluster != "" {
		return BlockService{}, ErrBlockServiceNotFound
	}
	backend, _, _ := strings.Cut(host, "#")
	return s.FindBlockService(backend, VolumeServiceTopic)
}

// VolumeMigrating reports whether Cinder treats the volume as migrating.
func VolumeMigrating(volume domain.Volume) bool {
	switch volume.MigrationStatus {
	case "", "deleting", "error", "success":
		return false
	}
	return true
}
