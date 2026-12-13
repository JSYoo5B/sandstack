package compute

import (
	"errors"
	"fmt"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var ErrInvalidRescue = errors.New("the rescue request is invalid")

type RescueError struct {
	Message string
}

func (e *RescueError) Error() string { return e.Message }

func (e *RescueError) Unwrap() error { return ErrInvalidRescue }

type ServerRescue struct {
	AdminPass *string
	ImageID   string
}

func (s *Servers) Rescue(request ActionRequest, serverID string, spec ServerRescue) (string, error) {
	if err := s.rescue(request, serverID, spec.ImageID); err != nil {
		return "", err
	}
	if spec.AdminPass != nil {
		return *spec.AdminPass, nil
	}
	return s.newPassword(), nil
}

func (s *Servers) rescue(request ActionRequest, serverID, imageID string) error {
	projectID := request.ProjectID
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.find(projectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	server := &record.server
	if err := request.checkLock(*server); err != nil {
		return err
	}
	if err := checkInstanceState("rescue", *server,
		domain.StatusActive, domain.StatusShutoff, domain.StatusError); err != nil {
		return err
	}
	if imageID != "" {
		image, err := s.images.Get(projectID, imageID)
		if err != nil || hasBlockDeviceMapping(image.Properties) {
			return &RescueError{Message: fmt.Sprintf("Requested rescue image '%s' is not supported", imageID)}
		}
	}
	if server.BootVolume != nil {
		return &RescueError{Message: fmt.Sprintf(
			"Instance %s cannot be rescued: Cannot rescue a volume-backed instance", server.ID)}
	}

	server.State = domain.StatusRescued
	server.Fault = nil
	server.UpdatedAt = s.compute.now().UTC()
	server.LaunchedAt = server.UpdatedAt
	s.compute.recordAction(record, request, domain.ActionRescue)
	return nil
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
	server.State = domain.StatusActive
	server.UpdatedAt = s.now().UTC()
	s.recordAction(record, request, domain.ActionUnrescue)
	return nil
}

func hasBlockDeviceMapping(properties map[string]string) bool {
	for _, key := range []string{"block_device_mapping", "img_block_device_mapping"} {
		if value := properties[key]; value != "" && value != "[]" {
			return true
		}
	}
	return false
}
