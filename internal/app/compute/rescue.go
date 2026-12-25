package compute

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var ErrInvalidRescue = errors.New("the rescue request is invalid")

type RescueError struct {
	Message string
}

func (e *RescueError) Error() string { return e.Message }

func (e *RescueError) Unwrap() error { return ErrInvalidRescue }

type RescueVolumeError struct {
	Message string
}

func (e *RescueVolumeError) Error() string { return e.Message }

func (e *RescueVolumeError) Unwrap() error { return ErrInvalidRescue }

type ServerRescue struct {
	AdminPass         *string
	ImageID           string
	AllowVolumeBacked bool
}

func (s *Servers) Rescue(request ActionRequest, serverID string, spec ServerRescue) (string, error) {
	s = s.scopedTo(request)
	if err := s.rescue(request, serverID, spec); err != nil {
		return "", err
	}
	if spec.AdminPass != nil {
		return *spec.AdminPass, nil
	}
	return s.newPassword(), nil
}

func (s *Servers) rescue(request ActionRequest, serverID string, spec ServerRescue) error {
	projectID := request.ProjectID
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.find(projectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	if err := record.refuseTPM("rescue"); err != nil {
		return err
	}
	server := &record.server
	if err := request.checkLock(*server); err != nil {
		return err
	}
	if err := checkLaunchedState("rescue", *server,
		domain.StatusActive, domain.StatusShutoff, domain.StatusError); err != nil {
		return err
	}
	var properties map[string]string
	if spec.ImageID != "" {
		image, err := s.images.Get(projectID, spec.ImageID)
		if err == nil {
			err := guestConstraints{properties: image.Properties}.checkImageProperties()
			if err != nil {
				return err
			}
		}
		if err != nil || hasBlockDeviceMapping(image.Properties) {
			return &RescueError{Message: fmt.Sprintf("Requested rescue image '%s' is not supported", spec.ImageID)}
		}
		properties = image.Properties
	}
	refusal, err := s.volumeNotInUse(request.Admin, projectID, *server)
	if err != nil {
		return err
	}
	if refusal != "" {
		return &RescueVolumeError{Message: refusal}
	}
	if server.BootVolume != nil {
		if spec.ImageID == "" {
			properties = s.snapshotImageMeta(projectID, *server).Properties
		}
		_, hasBus := properties["hw_rescue_bus"]
		_, hasDevice := properties["hw_rescue_device"]
		if !spec.AllowVolumeBacked || !hasBus || !hasDevice {
			return &RescueError{Message: fmt.Sprintf(
				"Instance %s cannot be rescued: Cannot rescue a volume-backed instance", server.ID)}
		}
	}
	return s.compute.perform(record, request, domain.ActionRescue, taskRescuing, func() error {
		imageID := cmp.Or(spec.ImageID, s.baseImageID(projectID, *server))
		if _, err := s.images.Get(projectID, imageID); err != nil {
			server.UpdatedAt = s.compute.now().UTC()
			s.compute.recordAction(record, request, domain.ActionRescue)
			failure := fmt.Sprintf("Image %s could not be found.", imageID)
			setEvents(record, failure, eventRescue)
			s.compute.recordFault(record, domain.Fault{Code: http.StatusNotFound, Message: failure})
			return nil
		}
		if server.Placed && s.compute.hasUnboundPort(*server) {
			s.compute.failAction(record, request, domain.ActionRescue, unboundRescue(server.ID))
			return nil
		}
		previousPower := server.PowerState
		record.guestGone = false
		server.SetGuestState(domain.StatusRescued)
		server.ClearFault()
		server.UpdatedAt = s.compute.now().UTC()
		server.LaunchedAt = server.UpdatedAt
		s.compute.recordAction(record, request, domain.ActionRescue)
		s.compute.rescueShares(record, previousPower)
		return nil
	}, nil)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4873-L4881
func (s *Servers) baseImageID(projectID string, server domain.Server) string {
	return cmp.Or(s.snapshotImageMeta(projectID, server).Properties[baseImageRefProperty], server.ImageID)
}

func (s *Service) Unrescue(request ActionRequest, serverID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	server := &record.server
	if err := request.checkLock(*server); err != nil {
		return err
	}
	if err := checkInstanceState("unrescue", *server, domain.StatusRescued); err != nil {
		return err
	}
	return s.perform(record, request, domain.ActionUnrescue, taskUnrescuing, func() error {
		server.SetGuestState(domain.StatusActive)
		server.UpdatedAt = s.now().UTC()
		s.recordAction(record, request, domain.ActionUnrescue)
		return nil
	}, nil)
}

// volumeNotInUse returns Nova's refusal for the first of the server's volumes
// that is not in use, or "". A volume that Cinder no longer has is an error,
// which Nova's rebuild, rescue and live migration do not expect.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4039-L4048
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/volume/cinder.py#L383-L388
func (s *Servers) volumeNotInUse(admin bool, projectID string, server domain.Server) (string, error) {
	var volumeIDs []string
	if server.BootVolume != nil && server.BootVolume.VolumeID != "" {
		volumeIDs = append(volumeIDs, server.BootVolume.VolumeID)
	}
	for _, attached := range server.AttachedVolumes {
		volumeIDs = append(volumeIDs, attached.VolumeID)
	}
	for _, volumeID := range volumeIDs {
		volume, err := s.volumes.Lookup(volumeAccess(s.volumes, admin, projectID, volumeID), volumeID)
		if err != nil {
			return "", err
		}
		if volume.State != volumedomain.StateInUse {
			return fmt.Sprintf("Invalid volume: volume '%s' status must be 'in-use'. Currently in '%s' status",
				volumeID, volume.State), nil
		}
	}
	return "", nil
}

func hasBlockDeviceMapping(properties map[string]string) bool {
	for _, key := range []string{"block_device_mapping", "img_block_device_mapping"} {
		if value := properties[key]; value != "" && value != "[]" {
			return true
		}
	}
	return false
}
