package volume

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrAttachmentNotFound       = errors.New("volume attachment not found")
	ErrInvalidAttachmentDevice  = errors.New("volume attachment device must be /dev/vd[b-z]")
	ErrAttachmentDeviceConflict = errors.New("requested volume attachment device is in use or none is free")
)

const (
	devicePrefix = "/dev/vd"
	rootDevice   = devicePrefix + "a"
)

type guestDevices struct {
	prefix string
	held   []string
}

// Attach associates an available volume with a server validated by the caller.
func (s *Service) Attach(projectID, serverID, volumeID, device string) (domain.Attachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, err := s.attachableVolume(projectID, serverID, volumeID)
	if err != nil {
		return domain.Attachment{}, err
	}
	device, err = s.attachmentDevice(serverID, device)
	if err != nil {
		return domain.Attachment{}, err
	}
	return s.attach(volume, serverID, device, domain.StateInUse)
}

func (s *Service) ReserveRoot(projectID, serverID, volumeID, device string) (domain.Attachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, err := s.attachableVolume(projectID, serverID, volumeID)
	if err != nil {
		return domain.Attachment{}, err
	}
	return s.attach(volume, serverID, cmp.Or(device, rootDevice), domain.StateReserved)
}

// HoldDevices records a server's boot disk names and the prefix of the devices
// attached later.
func (s *Service) HoldDevices(serverID, prefix string, held []string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.guestDevices[serverID] = guestDevices{prefix: prefix, held: slices.Clone(held)}
}

// ReleaseDevices forgets the device names of a server that was not created.
func (s *Service) ReleaseDevices(serverID string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.guestDevices, serverID)
}

// ReserveData reserves a boot data volume at the given or next free device.
func (s *Service) ReserveData(projectID, serverID, volumeID, device string) (domain.Attachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, err := s.attachableVolume(projectID, serverID, volumeID)
	if err != nil {
		return domain.Attachment{}, err
	}
	if device == "" {
		if device, err = s.attachmentDevice(serverID, ""); err != nil {
			return domain.Attachment{}, err
		}
	}
	return s.attach(volume, serverID, device, domain.StateReserved)
}

func (s *Service) CompleteReservation(projectID, volumeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.volumes[volumeID]
	if !ok || volume.ProjectID != projectID {
		return ErrVolumeNotFound
	}
	switch volume.State {
	case domain.StateReserved:
		s.updateState(volume, domain.StateInUse)
	case domain.StateInUse:
	default:
		return ErrVolumeStateConflict
	}
	return nil
}

func (s *Service) attachableVolume(projectID, serverID, volumeID string) (domain.Volume, error) {
	volume, ok := s.volumes[volumeID]
	if !ok || volume.ProjectID != projectID {
		return domain.Volume{}, ErrVolumeNotFound
	}
	if serverID == "" {
		return domain.Volume{}, ErrAttachmentNotFound
	}
	if volume.State != domain.StateAvailable {
		return domain.Volume{}, ErrVolumeStateConflict
	}
	return volume, nil
}

func (s *Service) attach(volume domain.Volume, serverID, device string, state domain.State) (domain.Attachment, error) {
	id, err := s.allocateID()
	if err != nil {
		return domain.Attachment{}, err
	}
	attachedAt := s.now().UTC()
	attachment := domain.Attachment{
		ID:         id,
		VolumeID:   volume.ID,
		ServerID:   serverID,
		Device:     device,
		AttachedAt: attachedAt,
	}
	volume.Attachment = attachment
	volume.State = state
	volume.UpdatedAt = attachedAt
	s.volumes[volume.ID] = volume
	s.attachmentVolumes[id] = volume.ID
	return attachment, nil
}

func (s *Service) GetAttachment(projectID, serverID, volumeID string) (domain.Attachment, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	volume, ok := s.volumes[volumeID]
	if !ok || volume.ProjectID != projectID {
		return domain.Attachment{}, ErrVolumeNotFound
	}
	if !computeAttachment(volume, serverID) {
		return domain.Attachment{}, ErrAttachmentNotFound
	}
	return volume.Attachment, nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L4266-L4303
func (s *Service) ReplaceAttachments(projectID, serverID string, reserved bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var attached []domain.Volume
	for _, volumeID := range s.attachmentVolumes {
		if volume := s.volumes[volumeID]; volume.ProjectID == projectID && computeAttachment(volume, serverID) {
			attached = append(attached, volume)
		}
	}
	for _, volume := range attached {
		id, err := s.allocateID()
		if err != nil {
			return err
		}
		delete(s.attachmentVolumes, volume.Attachment.ID)
		if volume.Attachment.MappingID == "" {
			volume.Attachment.MappingID = volume.Attachment.ID
		}
		volume.Attachment.ID = id
		volume.Attachment.AttachedAt = s.now().UTC()
		s.attachmentVolumes[id] = volume.ID
		state := volume.State
		if reserved {
			state = domain.StateReserved
		}
		s.updateState(volume, state)
	}
	return nil
}

// ListAttachments returns the server's attachments ordered by volume ID.
func (s *Service) ListAttachments(projectID, serverID string) []domain.Attachment {
	attachments := []domain.Attachment{}
	s.mu.RLock()
	for _, volumeID := range s.attachmentVolumes {
		volume := s.volumes[volumeID]
		if volume.ProjectID == projectID && computeAttachment(volume, serverID) {
			attachments = append(attachments, volume.Attachment)
		}
	}
	s.mu.RUnlock()
	slices.SortFunc(attachments, func(a, b domain.Attachment) int {
		return strings.Compare(a.VolumeID, b.VolumeID)
	})
	return attachments
}

func (s *Service) Detach(projectID, serverID, volumeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.volumes[volumeID]
	if !ok || volume.ProjectID != projectID {
		return ErrVolumeNotFound
	}
	if !computeAttachment(volume, serverID) {
		return ErrAttachmentNotFound
	}
	if volume.State == domain.StateBackingUp || volume.State == domain.StateExtending ||
		volume.State == domain.StateErrorExtending {
		return ErrVolumeStateConflict
	}
	s.removeAttachment(volume)
	return nil
}

func computeAttachment(volume domain.Volume, serverID string) bool {
	return volume.Attachment.ID != "" && !volume.Attachment.Legacy && !volume.Attachment.Managed &&
		volume.Attachment.ServerID == serverID
}

// removeAttachment runs with the service's write lock held.
func (s *Service) removeAttachment(volume domain.Volume) {
	delete(s.attachmentVolumes, volume.Attachment.ID)
	volume.Attachment = domain.Attachment{}
	if _, ok := volume.AdminMetadata[AttachedModeAdminMetadataKey]; ok {
		volume.AdminMetadata = maps.Clone(volume.AdminMetadata)
		delete(volume.AdminMetadata, AttachedModeAdminMetadataKey)
	}
	s.updateState(volume, domain.StateAvailable)
}

// attachmentDevice runs with the service's write lock held.
func (s *Service) attachmentDevice(serverID, requested string) (string, error) {
	if requested != "" &&
		(!strings.HasPrefix(requested, devicePrefix) || len(requested) != len(devicePrefix)+1 ||
			requested[len(devicePrefix)] < 'b' || requested[len(devicePrefix)] > 'z') {
		return "", ErrInvalidAttachmentDevice
	}
	layout, ok := s.guestDevices[serverID]
	if !ok {
		layout = guestDevices{prefix: devicePrefix, held: []string{rootDevice}}
	}
	used := make(map[string]bool)
	for _, name := range layout.held {
		used[name] = true
	}
	for _, volumeID := range s.attachmentVolumes {
		if volume := s.volumes[volumeID]; computeAttachment(volume, serverID) {
			used[volume.Attachment.Device] = true
		}
	}
	if requested != "" {
		if used[requested] {
			return "", ErrAttachmentDeviceConflict
		}
		return requested, nil
	}
	for letter := byte('a'); letter <= 'z'; letter++ {
		candidate := layout.prefix + string(letter)
		if !used[candidate] {
			return candidate, nil
		}
	}
	return "", ErrAttachmentDeviceConflict
}
