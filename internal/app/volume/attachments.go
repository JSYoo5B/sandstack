package volume

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrAttachmentNotFound = errors.New("volume attachment not found")
	// ErrTooManyDiskDevices is Nova's refusal of a fifth disk on an IDE bus. The
	// other buses have no limit by default.
	//
	// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L160-L210
	ErrTooManyDiskDevices = fmt.Errorf("The maximum allowed number of disk devices (%d) to attach to a "+
		"single instance has been exceeded.", IDEDiskLimit)
)

const (
	devicePrefix = "/dev/vd"
	rootDevice   = devicePrefix + "a"

	idePrefix = "/dev/hd"
	// IDEDiskLimit counts the disks of a server on an IDE bus.
	IDEDiskLimit = 4
)

// GuestDevices are the names that a server's boot disks hold and the prefix of
// the disks attached later. The root's name is first, and a swap disk that Nova
// has not named is empty. ConfigDrive is the prefix of the config drive, or empty
// without one. Ephemeral marks a disk that only the flavor names.
type GuestDevices struct {
	Prefix      string
	ConfigDrive string
	Held        []string
	Ephemeral   bool
}

// Attach associates an available volume with a server validated by the caller.
func (s *Service) Attach(projectID, serverID, volumeID string) (domain.Attachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, err := s.attachableVolume(projectID, serverID, volumeID)
	if err != nil {
		return domain.Attachment{}, err
	}
	device, err := s.attachmentDevice(serverID)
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

// NameDevices names the swap disk that a resize added and the volumes that a
// server got while it was offloaded, and returns the names of the local disks.
// Nova maps every unnamed volume, the one to name included, before it looks for a
// free name, so the first volume of a virtio server becomes /dev/vdc.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2204-L2213
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L13569-L13587
func (s *Service) NameDevices(serverID string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	unnamed := slices.DeleteFunc(s.serverAttachmentsLocked(serverID),
		func(attachment domain.Attachment) bool { return attachment.Device != "" })
	slices.SortFunc(unnamed, func(a, b domain.Attachment) int {
		return cmp.Or(a.AttachedAt.Compare(b.AttachedAt), strings.Compare(a.VolumeID, b.VolumeID))
	})
	var local []string
	if held := s.guestDevices[serverID].Held; len(held) > 0 {
		local = held[1:]
	}
	for i, name := range local {
		if name != "" {
			continue
		}
		device, err := s.deviceAfterUnnamed(serverID, len(unnamed))
		if err != nil {
			return slices.Clone(local), err
		}
		local[i] = device
	}
	for i, attachment := range unnamed {
		device, err := s.deviceAfterUnnamed(serverID, len(unnamed)-i)
		if err != nil {
			return slices.Clone(local), err
		}
		volume := s.volumes[attachment.VolumeID]
		attachment.Device = device
		volume.PutAttachment(attachment)
		s.volumes[volume.ID] = volume
	}
	return slices.Clone(local), nil
}

func (s *Service) SwapAttachment(projectID, serverID, volumeID, newVolumeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.volumes[volumeID]
	if !ok {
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

// HoldDevices records the disks of a server that its volumes share the names with.
func (s *Service) HoldDevices(serverID string, devices GuestDevices) {
	s.mu.Lock()
	defer s.mu.Unlock()

	devices.Held = slices.Clone(devices.Held)
	s.guestDevices[serverID] = devices
}

// ForgetServer drops the device names and the lost attachments of a server that
// was not created or no longer exists.
func (s *Service) ForgetServer(serverID string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.guestDevices, serverID)
	s.orphaned = slices.DeleteFunc(s.orphaned, func(lost domain.Attachment) bool { return lost.ServerID == serverID })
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
		if device, err = s.attachmentDevice(serverID); err != nil {
			return domain.Attachment{}, err
		}
	}
	return s.attach(volume, serverID, device, domain.StateReserved)
}

func (s *Service) CompleteReservation(serverID, volumeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.volumes[volumeID]
	if !ok {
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

func (s *Service) GetAttachment(serverID, volumeID string) (domain.Attachment, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	volume, ok := s.volumes[volumeID]
	if !ok {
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
func (s *Service) ReplaceAttachments(serverID string, reserved bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, attachment := range s.serverAttachmentsLocked(serverID) {
		volume := s.volumes[attachment.VolumeID]
		status := attachment.Status
		if reserved {
			status = domain.AttachStatusReserved
		}
		volume, err := s.replaceAttachmentLocked(volume, attachment, status)
		if err != nil {
			return err
		}
		state := volume.State
		if reserved {
			state = detachedState(volume)
		}
		s.updateState(volume, state)
	}
	return nil
}

func (s *Service) replaceAttachmentLocked(
	volume domain.Volume, attachment domain.Attachment, status domain.AttachStatus,
) (domain.Volume, error) {
	id, err := s.allocateID()
	if err != nil {
		return domain.Volume{}, err
	}
	delete(s.attachmentVolumes, attachment.ID)
	volume.RemoveAttachment(attachment.ID)
	attachment.MappingID = cmp.Or(attachment.MappingID, attachment.ID)
	attachment.ID = id
	attachment.AttachedAt = s.now().UTC()
	attachment.Rewritten, attachment.Unconnected, attachment.GuestDevice = false, false, ""
	attachment.HostName, attachment.Mode, attachment.ConnectionInfo = "", "", nil
	attachment.Status = status
	volume.PutAttachment(attachment)
	s.attachmentVolumes[id] = volume.ID
	return volume, nil
}

// MissingVolumeError reports a mapped volume that Cinder no longer has.
type MissingVolumeError struct {
	VolumeID string
}

func (e MissingVolumeError) Error() string { return "Volume " + e.VolumeID + " could not be found." }

func (e MissingVolumeError) Unwrap() error { return ErrVolumeNotFound }

// LostAttachmentError reports a mapped attachment that Cinder no longer has.
type LostAttachmentError struct {
	AttachmentID string
}

func (e LostAttachmentError) Error() string {
	return "Volume attachment " + e.AttachmentID + " could not be found."
}

// RenewAttachments reserves each mapped volume for the server again and then
// deletes its old attachment, which may already be gone. It returns the new
// attachments. It stops at the first volume that Cinder refuses and keeps the
// renewed attachments of the volumes before it.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L6461-L6487
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2420-L2510
func (s *Service) RenewAttachments(serverID string, mapped []domain.Attachment) ([]domain.Attachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var renewed []domain.Attachment
	for _, attachment := range mapped {
		volume, ok := s.volumes[attachment.VolumeID]
		if !ok {
			return renewed, MissingVolumeError{VolumeID: attachment.VolumeID}
		}
		if err := reservationRefusal(volume, serverID); err != nil {
			return renewed, err
		}
		_, live := volume.FindAttachment(attachment.ID)
		state := reservedState(volume)
		volume, err := s.replaceAttachmentLocked(volume, attachment, domain.AttachStatusReserved)
		if err != nil {
			return renewed, err
		}
		if live {
			state = detachedState(volume)
		} else {
			s.forgetOrphanLocked(serverID, volume.ID)
		}
		s.updateState(volume, state)
		reserved, _ := volume.ServerAttachment(serverID)
		renewed = append(renewed, reserved)
	}
	return renewed, nil
}

// ConnectAttachments connects the mapped volumes to the server's host and marks
// them in use. It stops at the first volume that Cinder refuses and leaves the
// volumes before it in use.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/block_device.py#L686-L810
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2524-L2585
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/attachments.py#L289-L305
func (s *Service) ConnectAttachments(mapped []domain.Attachment) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, attachment := range mapped {
		volume, ok := s.volumes[attachment.VolumeID]
		if !ok {
			return MissingVolumeError{VolumeID: attachment.VolumeID}
		}
		connected, ok := volume.FindAttachment(attachment.ID)
		if !ok {
			return LostAttachmentError{AttachmentID: attachment.ID}
		}
		if strings.Contains(string(volume.State), "error") {
			return AttachmentErrorStateError{Operation: "updated", VolumeID: volume.ID, State: volume.State}
		}
		connected.Status, connected.Unconnected = domain.AttachStatusAttached, false
		volume.PutAttachment(connected)
		s.updateState(volume, domain.StateInUse)
	}
	return nil
}

func (s *Service) forgetOrphanLocked(serverID, volumeID string) {
	s.orphaned = slices.DeleteFunc(s.orphaned, func(lost domain.Attachment) bool {
		return lost.ServerID == serverID && lost.VolumeID == volumeID
	})
}

// DropStaleAttachments forgets the server's attachments that Cinder lost and
// returns their volumes. It also deletes the attachments that name the server
// on the project's volumes but that Nova did not create.
func (s *Service) DropStaleAttachments(projectID, serverID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	var lost []string
	s.orphaned = slices.DeleteFunc(s.orphaned, func(attachment domain.Attachment) bool {
		if attachment.ServerID != serverID {
			return false
		}
		lost = append(lost, attachment.VolumeID)
		return true
	})
	for id, volumeID := range s.attachmentVolumes {
		volume := s.volumes[volumeID]
		attachment, ok := volume.FindAttachment(id)
		if ok && !attachment.Compute() && attachment.ServerID == serverID && volume.ProjectID == projectID {
			s.removeAttachment(volume, id)
		}
	}
	return lost
}

// ListAttachments returns the server's attachments ordered by volume ID.
func (s *Service) ListAttachments(serverID string) []domain.Attachment {
	s.mu.RLock()
	attachments := s.serverAttachmentsLocked(serverID)
	s.mu.RUnlock()
	slices.SortFunc(attachments, func(a, b domain.Attachment) int {
		return strings.Compare(a.VolumeID, b.VolumeID)
	})
	return attachments
}

func (s *Service) serverAttachmentsLocked(serverID string) []domain.Attachment {
	attachments := []domain.Attachment{}
	for id, volumeID := range s.attachmentVolumes {
		volume := s.volumes[volumeID]
		attachment, ok := volume.FindAttachment(id)
		if ok && attachment.Compute() && attachment.ServerID == serverID {
			attachments = append(attachments, guestView(attachment))
		}
	}
	return attachments
}

func (s *Service) Detach(serverID, volumeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.volumes[volumeID]
	if !ok {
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
func (s *Service) ReleaseAttachment(serverID, volumeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.volumes[volumeID]
	if !ok {
		return ErrVolumeNotFound
	}
	attachment, ok := volume.ServerAttachment(serverID)
	if !ok {
		s.forgetOrphanLocked(serverID, volumeID)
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

// attachmentDevice names the config drive after the disks that the server has,
// and then the new one. It runs with the service's write lock held.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L13569-L13587
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L567-L663
func (s *Service) attachmentDevice(serverID string) (string, error) {
	return s.deviceAfterUnnamed(serverID, 0)
}

// deviceAfterUnnamed maps the disks in Nova's order and returns the next name.
// An unnamed local disk ignores the names of the volumes, and an ephemeral disk
// that Nova has not mapped gives way to a volume that has its name.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L309-L320
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L615-L663
func (s *Service) deviceAfterUnnamed(serverID string, unnamed int) (string, error) {
	layout, ok := s.guestDevices[serverID]
	if !ok {
		layout = GuestDevices{Prefix: devicePrefix, Held: []string{rootDevice}}
	}
	attached := make(map[string]bool)
	for _, volumeID := range s.attachmentVolumes {
		if attachment, ok := s.volumes[volumeID].ServerAttachment(serverID); ok {
			attached[guestView(attachment).Device] = true
		}
	}
	used := make(map[string]bool)
	if layout.Ephemeral {
		name, err := nextDevice(layout.Prefix, map[string]bool{layout.Held[0]: true})
		if err != nil {
			return "", err
		}
		used[name] = !attached[name]
	}
	for _, name := range layout.Held {
		used[name] = true
	}
	for _, name := range layout.Held {
		if name != "" {
			continue
		}
		name, err := nextDevice(layout.Prefix, used)
		if err != nil {
			return "", err
		}
		used[name] = true
	}
	maps.Copy(used, attached)
	for range unnamed {
		name, err := nextDevice(layout.Prefix, used)
		if err != nil {
			return "", err
		}
		used[name] = true
	}
	if layout.ConfigDrive != "" {
		drive, err := nextDevice(layout.ConfigDrive, used)
		if err != nil {
			return "", err
		}
		used[drive] = true
	}
	return nextDevice(layout.Prefix, used)
}

func nextDevice(prefix string, used map[string]bool) (string, error) {
	for index := 0; prefix != idePrefix || index < IDEDiskLimit; index++ {
		if candidate := domain.DeviceName(prefix, index); !used[candidate] {
			return candidate, nil
		}
	}
	return "", ErrTooManyDiskDevices
}
