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

func (s *Service) AttachUnnamed(projectID, serverID, volumeID string) (domain.Attachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, err := s.attachableVolume(projectID, serverID, volumeID)
	if err != nil {
		return domain.Attachment{}, err
	}
	attachment, err := s.attach(volume, serverID, "", domain.StateInUse)
	if err != nil {
		return domain.Attachment{}, err
	}
	attached := s.volumes[volumeID]
	attachment.Unconnected = true
	attached.PutAttachment(attachment)
	s.volumes[volumeID] = attached
	return attachment, nil
}

func (s *Service) NameDevices(projectID, serverID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	unnamed := slices.DeleteFunc(s.serverAttachmentsLocked(projectID, serverID),
		func(attachment domain.Attachment) bool { return attachment.Device != "" })
	slices.SortFunc(unnamed, func(a, b domain.Attachment) int {
		return cmp.Or(a.AttachedAt.Compare(b.AttachedAt), strings.Compare(a.VolumeID, b.VolumeID))
	})
	for _, attachment := range unnamed {
		device, err := s.attachmentDevice(serverID, "")
		if err != nil {
			return err
		}
		volume := s.volumes[attachment.VolumeID]
		attachment.Device = device
		volume.PutAttachment(attachment)
		s.volumes[volume.ID] = volume
	}
	return nil
}

func (s *Service) SwapAttachment(projectID, serverID, volumeID, newVolumeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.volumes[volumeID]
	if !ok || volume.ProjectID != projectID {
		return ErrVolumeNotFound
	}
	old, ok := volume.ServerAttachment(serverID)
	if !ok {
		return ErrAttachmentNotFound
	}
	replacement, err := s.attachableVolume(projectID, serverID, newVolumeID)
	if err != nil {
		return err
	}
	attachment, err := s.attach(replacement, serverID, old.Device, domain.StateInUse)
	if err != nil {
		return err
	}
	attachment.MappingID = cmp.Or(old.MappingID, old.ID)
	replacement = s.volumes[newVolumeID]
	replacement.PutAttachment(attachment)
	s.volumes[newVolumeID] = replacement
	s.removeAttachment(volume, old.ID)
	return nil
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

func (s *Service) CompleteReservation(projectID, serverID, volumeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.volumes[volumeID]
	if !ok || volume.ProjectID != projectID {
		return ErrVolumeNotFound
	}
	attachment, reserved := volume.ServerAttachment(serverID)
	reserved = reserved && (attachment.Status == domain.AttachStatusReserved || attachment.Unconnected)
	if reserved {
		attachment.Status, attachment.Unconnected = domain.AttachStatusAttached, false
		volume.PutAttachment(attachment)
	}
	switch {
	case volume.State == domain.StateReserved, volume.State == domain.StateInUse && reserved:
		s.updateState(volume, domain.StateInUse)
	case volume.State == domain.StateInUse:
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
	if volume.State != domain.StateAvailable && !(volume.Multiattach && volume.State == domain.StateInUse) {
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
		Status:     domain.AttachStatusAttached,
		AttachedAt: attachedAt,
	}
	if state == domain.StateReserved {
		attachment.Status = domain.AttachStatusReserved
	}
	volume.PutAttachment(attachment)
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
	attachment, ok := volume.ServerAttachment(serverID)
	if !ok {
		return domain.Attachment{}, ErrAttachmentNotFound
	}
	return guestView(attachment), nil
}

func guestView(attachment domain.Attachment) domain.Attachment {
	attachment.Device = cmp.Or(attachment.GuestDevice, attachment.Device)
	return attachment
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L4266-L4303
func (s *Service) ReplaceAttachments(projectID, serverID string, reserved bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.replaceAttachmentsLocked(projectID, serverID, reserved, func(domain.State) bool { return reserved })
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L6461-L6480
func (s *Service) OffloadAttachments(projectID, serverID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.replaceAttachmentsLocked(projectID, serverID, true, func(state domain.State) bool {
		return state == domain.StateInUse || state == domain.StateAttaching
	})
}

func (s *Service) replaceAttachmentsLocked(
	projectID, serverID string, reserved bool, settles func(domain.State) bool,
) error {
	for _, attachment := range s.serverAttachmentsLocked(projectID, serverID) {
		id, err := s.allocateID()
		if err != nil {
			return err
		}
		volume := s.volumes[attachment.VolumeID]
		delete(s.attachmentVolumes, attachment.ID)
		volume.RemoveAttachment(attachment.ID)
		if attachment.MappingID == "" {
			attachment.MappingID = attachment.ID
		}
		attachment.ID = id
		attachment.AttachedAt = s.now().UTC()
		attachment.Rewritten, attachment.Unconnected, attachment.GuestDevice = false, false, ""
		attachment.HostName, attachment.Mode, attachment.ConnectionInfo = "", "", nil
		if reserved {
			attachment.Status = domain.AttachStatusReserved
		}
		volume.PutAttachment(attachment)
		s.attachmentVolumes[id] = volume.ID
		state := volume.State
		if settles(state) {
			state = detachedState(volume)
		}
		s.updateState(volume, state)
	}
	return nil
}

// ListAttachments returns the server's attachments ordered by volume ID.
func (s *Service) ListAttachments(projectID, serverID string) []domain.Attachment {
	s.mu.RLock()
	attachments := s.serverAttachmentsLocked(projectID, serverID)
	s.mu.RUnlock()
	slices.SortFunc(attachments, func(a, b domain.Attachment) int {
		return strings.Compare(a.VolumeID, b.VolumeID)
	})
	return attachments
}

func (s *Service) serverAttachmentsLocked(projectID, serverID string) []domain.Attachment {
	attachments := []domain.Attachment{}
	for id, volumeID := range s.attachmentVolumes {
		volume := s.volumes[volumeID]
		attachment, ok := volume.FindAttachment(id)
		if ok && volume.ProjectID == projectID && attachment.Compute() && attachment.ServerID == serverID {
			attachments = append(attachments, guestView(attachment))
		}
	}
	return attachments
}

func (s *Service) Detach(projectID, serverID, volumeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.volumes[volumeID]
	if !ok || volume.ProjectID != projectID {
		return ErrVolumeNotFound
	}
	attachment, ok := volume.ServerAttachment(serverID)
	if !ok {
		return ErrAttachmentNotFound
	}
	if volume.State == domain.StateBackingUp || volume.State == domain.StateExtending ||
		volume.State == domain.StateErrorExtending {
		return ErrVolumeStateConflict
	}
	s.removeAttachment(volume, attachment.ID)
	return nil
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L2233-L2300
func (s *Service) ReleaseAttachment(projectID, serverID, volumeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.volumes[volumeID]
	if !ok || volume.ProjectID != projectID {
		return ErrVolumeNotFound
	}
	attachment, ok := volume.ServerAttachment(serverID)
	if !ok {
		return ErrAttachmentNotFound
	}
	s.removeAttachment(volume, attachment.ID)
	if s.volumes[volumeID].State != domain.StateExtending {
		delete(s.extensions, volumeID)
		delete(s.origins, volumeID)
	}
	return nil
}

// removeAttachment runs with the service's write lock held.
func (s *Service) removeAttachment(volume domain.Volume, attachmentID string) {
	delete(s.attachmentVolumes, attachmentID)
	volume.RemoveAttachment(attachmentID)
	if _, ok := volume.AdminMetadata[AttachedModeAdminMetadataKey]; ok {
		volume.AdminMetadata = maps.Clone(volume.AdminMetadata)
		delete(volume.AdminMetadata, AttachedModeAdminMetadataKey)
	}
	state := detachedState(volume)
	if state == domain.StateAvailable && keepsStatusWhenDetached(volume) {
		state = volume.State
	}
	s.updateState(volume, state)
}

func keepsStatusWhenDetached(volume domain.Volume) bool {
	switch volume.MigrationStatus {
	case "success", "error":
		return false
	case "":
		return volume.State == stateUploading
	}
	return true
}

func detachedState(volume domain.Volume) domain.State {
	state := domain.StateAvailable
	for _, attachment := range volume.Attachments {
		switch attachment.Status {
		case domain.AttachStatusAttached:
			return domain.StateInUse
		case domain.AttachStatusAttaching:
			state = domain.StateAttaching
		case domain.AttachStatusReserved:
			if state == domain.StateAvailable {
				state = domain.StateReserved
			}
		}
	}
	return state
}

func (s *Service) detachAllLocked(volume *domain.Volume) {
	for _, attachment := range volume.Attachments {
		delete(s.attachmentVolumes, attachment.ID)
	}
	volume.Attachments = nil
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
		if attachment, ok := s.volumes[volumeID].ServerAttachment(serverID); ok {
			used[guestView(attachment).Device] = true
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
