package volume

import (
	"errors"
	"maps"
	"strings"
	"unicode"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	AttachedModeAdminMetadataKey = "attached_mode"
	AttachModeReadWrite          = "rw"
	AttachModeReadOnly           = "ro"
)

var (
	ErrVolumeAlreadyAttached = stateError("volume is already attached and multiple attachments are not enabled")
	ErrBeginDetachingState   = stateError(
		"Unable to detach volume. Volume status must be 'in-use' and attach_status must be 'attached' to detach.")
	ErrAttachInMaintenance  = stateError("The volume cannot be attached in maintenance mode.")
	ErrAttachModeConflict   = stateError("being attached by different mode")
	ErrMismatchedAttachment = errors.New("Mismatched volume and attachment")
)

type stateError string

func (e stateError) Error() string {
	return string(e)
}

func (e stateError) Is(target error) bool {
	return target == ErrVolumeStateConflict
}

type ReserveStateError struct {
	State       domain.State
	Multiattach bool
}

func (e ReserveStateError) Error() string {
	statuses := "available"
	if e.Multiattach {
		statuses = "available or in-use"
	}
	return "Volume status must be " + statuses + " to reserve, but the status is " + string(e.State) + "."
}

func (e ReserveStateError) Is(target error) bool {
	return target == ErrVolumeStateConflict
}

type AttachModeError struct {
	Mode     string
	VolumeID string
}

func (e AttachModeError) Error() string {
	return "Invalid attaching mode '" + e.Mode + "' for volume " + e.VolumeID + "."
}

type ActionStateError struct {
	Action   string
	Expected string
	State    domain.State
}

func (e ActionStateError) Error() string {
	return "Volume status must be " + e.Expected + " to " + e.Action + ", but the status is " + string(e.State) + "."
}

func (e ActionStateError) Is(target error) bool {
	return target == ErrVolumeStateConflict
}

type ComputeAttachmentError struct {
	ServerID string
}

func (e ComputeAttachmentError) Error() string {
	return "Detach volume from instance " + e.ServerID + " using the Compute API"
}

type AttachRequest struct {
	InstanceUUID string
	HostName     string
	MountPoint   string
	Mode         string
}

func (s *Service) Reserve(projectID, volumeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	if volume.State != domain.StateAvailable && !(volume.Multiattach && volume.State == domain.StateInUse) {
		return ReserveStateError{State: volume.State, Multiattach: volume.Multiattach}
	}
	s.updateState(volume, domain.StateAttaching)
	return nil
}

func (s *Service) Unreserve(projectID, volumeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	if volume.State != domain.StateAttaching {
		return nil
	}
	s.updateState(volume, settledState(volume))
	return nil
}

func (s *Service) BeginDetaching(projectID, volumeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	settled := migrationSettled(volume)
	if settled && volume.State == domain.StateInUse && s.hasAttachedStatus(volume) {
		s.updateState(volume, domain.StateDetaching)
		return nil
	}
	if settled {
		return ErrBeginDetachingState
	}
	return nil
}

func (s *Service) RollDetaching(projectID, volumeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	if volume.State == domain.StateDetaching {
		s.updateState(volume, domain.StateInUse)
	}
	return nil
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L1402-L1488
func (s *Service) LegacyAttach(projectID, volumeID string, request AttachRequest) (domain.Attachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return domain.Attachment{}, ErrVolumeNotFound
	}
	if volume.State == domain.StateMaintenance {
		return domain.Attachment{}, ErrAttachInMaintenance
	}
	if _, exists := volume.AdminMetadata[ReadOnlyAdminMetadataKey]; !exists {
		volume.AdminMetadata = maps.Clone(volume.AdminMetadata)
		if volume.AdminMetadata == nil {
			volume.AdminMetadata = map[string]string{}
		}
		volume.AdminMetadata[ReadOnlyAdminMetadataKey] = "False"
		s.volumes[volume.ID] = volume
	}
	if volume.AdminMetadata[ReadOnlyAdminMetadataKey] == "True" && request.Mode != AttachModeReadOnly {
		return domain.Attachment{}, AttachModeError{Mode: request.Mode, VolumeID: volume.ID}
	}
	attachedMode := volume.AdminMetadata[AttachedModeAdminMetadataKey]
	if volume.State == domain.StateAttaching && attachedMode != "" && attachedMode != request.Mode {
		return domain.Attachment{}, ErrAttachModeConflict
	}
	hostName := ""
	if request.HostName != "" {
		hostName = SanitizeHostName(request.HostName)
	}
	for _, existing := range volume.Attachments {
		if (request.InstanceUUID != "" && existing.ServerID == request.InstanceUUID) ||
			(request.InstanceUUID == "" && hostName != "" && AttachedHost(existing) == hostName) {
			s.updateState(volume, domain.StateInUse)
			return existing, nil
		}
	}
	if volume.State == domain.StateInUse && !volume.Multiattach && volume.MigrationStatus == "" {
		return domain.Attachment{}, ErrVolumeAlreadyAttached
	}
	if volume.Unscheduled || pendingCompletion(volume.State) {
		return domain.Attachment{}, ActionStateError{Action: "attach", Expected: "available or attaching", State: volume.State}
	}
	id, err := s.allocateID()
	if err != nil {
		return domain.Attachment{}, err
	}
	attachedAt := s.now().UTC()
	attachment := domain.Attachment{
		ID:         id,
		VolumeID:   volume.ID,
		ServerID:   request.InstanceUUID,
		HostName:   hostName,
		Device:     request.MountPoint,
		Mode:       request.Mode,
		Legacy:     true,
		Status:     domain.AttachStatusAttached,
		AttachedAt: attachedAt,
	}
	volume.AdminMetadata = maps.Clone(volume.AdminMetadata)
	volume.AdminMetadata[AttachedModeAdminMetadataKey] = request.Mode
	volume.PutAttachment(attachment)
	volume.State = domain.StateInUse
	volume.UpdatedAt = attachedAt
	s.volumes[volume.ID] = volume
	s.attachmentVolumes[id] = volume.ID
	return attachment, nil
}

func (s *Service) LegacyDetach(projectID, volumeID, attachmentID string, sources ...RequestSource) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	volume, ok := s.ownedVolume(projectID, volumeID)
	if !ok {
		return ErrVolumeNotFound
	}
	if fromService(sources) {
		switch {
		case volume.State == domain.StateMaintenance:
			return ErrDetachInMaintenance
		case pendingCompletion(volume.State):
			return ActionStateError{Action: "detach", Expected: "in-use or detaching", State: volume.State}
		}
		return s.detachForServiceLocked(volume, attachmentID, false)
	}
	var attachment domain.Attachment
	switch {
	case attachmentID != "":
		if owner, exists := s.volumes[s.attachmentVolumes[attachmentID]]; exists && owner.ProjectID == projectID {
			attachment, _ = owner.FindAttachment(attachmentID)
		}
		if attachment.ID == "" {
			return ComputeAttachmentError{}
		}
	case len(volume.Attachments) > 1:
		return ComputeAttachmentError{}
	case volume.Attached():
		attachment = volume.Attachments[0]
	}
	if attachment.ID != "" {
		if attachment.VolumeID != volume.ID {
			return ErrMismatchedAttachment
		}
		if connectedToServer(attachment) {
			return ComputeAttachmentError{ServerID: attachment.ServerID}
		}
	}
	if volume.State == domain.StateMaintenance {
		return ErrDetachInMaintenance
	}
	if attachment.ID != "" {
		if pendingCompletion(volume.State) {
			return ActionStateError{Action: "detach", Expected: "in-use or detaching", State: volume.State}
		}
		s.removeUsedAttachmentLocked(volume, attachment.ID)
		return nil
	}
	if pendingCompletion(volume.State) {
		return ActionStateError{Action: "detach", Expected: "available or attaching", State: volume.State}
	}
	s.updateState(volume, domain.StateAvailable)
	return nil
}

func pendingCompletion(state domain.State) bool {
	switch state {
	case domain.StateCreating, domain.StateDownloading, domain.StateExtending, domain.StateBackingUp,
		domain.StateRestoring, domain.StateRestoringBackup, domain.StateReverting:
		return true
	}
	return false
}

func SanitizeHostName(hostName string) string {
	var builder strings.Builder
	for _, r := range hostName {
		switch {
		case r > unicode.MaxLatin1:
		case r == ' ' || r == '_':
			builder.WriteRune('-')
		case r == '.' || r == '-' || unicode.IsLetter(r) || unicode.IsNumber(r):
			builder.WriteRune(r)
		}
	}
	return strings.Trim(strings.ToLower(builder.String()), ".-")
}
