package volume

import (
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const backendSnapshotPrefix = "_snapshot-"

type unmanagedVolume struct {
	size     int
	snapshot bool
	origin   string
}

type BackendObject struct {
	Name     string
	Size     int
	CinderID string
	Origin   string
}

func backendVolumeName(id string) string { return backendVolumePrefix + id }

func backendSnapshotName(id string) string { return backendSnapshotPrefix + id }

func onBackend(volume domain.Volume) bool {
	switch volume.State {
	case domain.StateCreating, domain.StateError, domain.StateManaging, domain.StateErrorManaging:
		return false
	}
	return !volume.Unscheduled
}

func snapshotOnBackend(snapshot domain.Snapshot) bool {
	return !snapshot.Unscheduled && snapshot.State != domain.StateCreating && snapshot.State != domain.StateError
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/drivers/lvm.py#L726-L774
func (s *Service) BackendVolumes() []BackendObject {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var objects []BackendObject
	for id, volume := range s.volumes {
		if onBackend(volume) {
			objects = append(objects, BackendObject{Name: backendVolumeName(id), Size: volume.Size, CinderID: id})
		}
	}
	for name, object := range s.unmanaged {
		if !object.snapshot {
			objects = append(objects, BackendObject{Name: name, Size: object.size})
		}
	}
	return objects
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/drivers/lvm.py#L726-L774
func (s *Service) BackendSnapshots() []BackendObject {
	s.mu.RLock()
	defer s.mu.RUnlock()
	volumes := map[string]bool{}
	for id, volume := range s.volumes {
		volumes[backendVolumeName(id)] = onBackend(volume)
	}
	for name, object := range s.unmanaged {
		if !object.snapshot {
			volumes[name] = true
		}
	}
	var objects []BackendObject
	add := func(object BackendObject) {
		if !volumes[object.Origin] {
			object.Origin = ""
		}
		objects = append(objects, object)
	}
	for id, snapshot := range s.snapshots {
		if snapshotOnBackend(snapshot) {
			add(BackendObject{
				Name: backendSnapshotName(id), Size: snapshot.Size, CinderID: id,
				Origin: backendVolumeName(snapshot.VolumeID),
			})
		}
	}
	for name, object := range s.unmanaged {
		if object.snapshot {
			add(BackendObject{Name: name, Size: object.size, Origin: object.origin})
		}
	}
	return objects
}

func (s *Service) completeManageLocked(volume domain.Volume) error {
	size := managedVolumeSize
	if volume.ManageSource != "" {
		object, found := s.unmanaged[volume.ManageSource]
		if !found {
			s.updateState(volume, domain.StateErrorManaging)
			return ErrVolumeStateConflict
		}
		size = object.size
	}
	if err := s.checkExtendQuotaLocked(TypeViewer{ProjectID: volume.ProjectID, Admin: true}, volume, size); err != nil {
		s.updateState(volume, domain.StateErrorManaging)
		return err
	}
	delete(s.unmanaged, volume.ManageSource)
	volume.Size = size
	s.updateState(volume, domain.StateAvailable)
	return nil
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/manager/manage_existing_snapshot.py
func (s *Service) adoptSnapshotLocked(snapshot *domain.Snapshot) bool {
	object, found := s.unmanaged[snapshot.ManageSource]
	if !found {
		return false
	}
	if increase := object.size - snapshot.Size; increase > 0 {
		typeName := s.VolumeTypeName(s.volumes[snapshot.VolumeID].TypeID)
		if s.checkReservationLocked(snapshot.ProjectID, "snapshots", increase, map[string]int{
			"gigabytes": increase, "gigabytes_" + typeName: increase,
		}, nil) != nil {
			return false
		}
	}
	delete(s.unmanaged, snapshot.ManageSource)
	snapshot.Size = object.size
	return true
}
