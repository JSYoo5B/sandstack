package volume

import (
	"errors"
	"maps"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

type ManageVolume struct {
	ProjectID   string
	UserID      string
	VolumeType  string
	Name        string
	Description string
	Metadata    map[string]string
	Bootable    bool
	SourceName  string
	Zone        domain.NullableText
}

const managedVolumeSize = 1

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

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/api/manage_existing.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/drivers/lvm.py#L663-L700
func (s *Service) ManageExistingVolume(request ManageVolume) (domain.Volume, error) {
	typeID, err := s.resolveCreateVolumeType(TypeViewer{ProjectID: request.ProjectID, Admin: true}, request.VolumeType)
	if err != nil {
		return domain.Volume{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkVolumeQuotaLocked(request.ProjectID, typeID, 0); err != nil {
		return domain.Volume{}, err
	}
	id, err := s.allocateID()
	if err != nil {
		return domain.Volume{}, err
	}
	volume := domain.Volume{
		ID: id, ProjectID: request.ProjectID, UserID: request.UserID,
		Name:        domain.NullableText{Value: request.Name, Valid: request.Name != ""},
		Description: domain.NullableText{Value: request.Description, Valid: request.Description != ""},
		TypeID:      typeID, Multiattach: s.multiattachType(typeID), Metadata: maps.Clone(request.Metadata),
		Bootable: request.Bootable, CreatedAt: s.now().UTC(), State: domain.StateManaging,
		ManagedZone: request.Zone,
	}
	_, known := s.unmanaged[request.SourceName]
	if known {
		volume.ManageSource = request.SourceName
	}
	accepted := cloneVolume(volume)
	switch {
	case s.scheduleFailureLocked(typeID, 0) != "":
		volume.State, volume.Unscheduled, volume.UpdatedAt = domain.StateErrorManaging, true, volume.CreatedAt
	case s.completesOperations && !known:
		volume.State, volume.UpdatedAt = domain.StateErrorManaging, volume.CreatedAt
	}
	s.volumes[id] = volume
	switch {
	case volume.State != domain.StateManaging:
	case s.completesOperations:
		_ = s.completeManageLocked(volume)
	default:
		s.creations[id] = pendingCreation{work: domain.StateManaging}
	}
	return accepted, nil
}

type ManageSnapshot struct {
	ProjectID   string
	UserID      string
	Name        domain.NullableText
	Description domain.NullableText
	Metadata    map[string]string
	SourceName  string
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/manager/manage_existing_snapshot.py
func (s *Service) ManageExistingSnapshot(volumeID string, request ManageSnapshot) (domain.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	volume, ok := s.volumes[volumeID]
	if !ok {
		return domain.Snapshot{}, ErrVolumeNotFound
	}
	if err := s.checkSnapshotQuotaLocked(request.ProjectID, volume); err != nil {
		return domain.Snapshot{}, err
	}
	id, err := s.allocateID()
	if err != nil {
		return domain.Snapshot{}, err
	}
	snapshot := domain.Snapshot{
		ID: id, ProjectID: request.ProjectID, UserID: request.UserID, VolumeID: volumeID,
		Name: request.Name, Description: request.Description, Size: volume.Size,
		CreatedAt: s.now().UTC(), State: domain.StateCreating, Metadata: copyMetadata(request.Metadata),
		Managed: true,
	}
	_, known := s.unmanaged[request.SourceName]
	if known {
		snapshot.ManageSource = request.SourceName
	}
	accepted := cloneSnapshot(snapshot)
	placed := hasCapacity(s.poolCapabilitiesLocked(), volume.Size)
	if !placed || s.completesOperations && !known {
		snapshot.State, snapshot.Unscheduled, snapshot.UpdatedAt = domain.StateError, true, snapshot.CreatedAt
	}
	s.snapshots[id] = snapshot
	switch {
	case snapshot.State != domain.StateCreating:
	case s.completesOperations:
		_ = s.finishSnapshotCreationLocked(id, false)
	default:
		s.creations[id] = pendingCreation{work: domain.StateCreating}
	}
	return accepted, nil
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
