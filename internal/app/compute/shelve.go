package compute

import (
	"errors"
	"fmt"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const shelvedImageSuffix = "-shelved"

var ErrShelveOffloadForbidden = errors.New(
	"Policy doesn't allow os_compute_api:os-shelve:shelve_offload to be performed.")

var shelvedStates = []domain.Status{domain.StatusShelved, domain.StatusShelvedOffloaded}

type NotReadyError struct {
	ServerID string
}

func (e *NotReadyError) Error() string { return fmt.Sprintf("Instance %s is not ready", e.ServerID) }

func (s *Servers) Shelve(request ActionRequest, serverID string) error {
	projectID := request.ProjectID
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.find(projectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	server := &record.server
	if server.Locked {
		return &LockedError{ServerID: server.ID}
	}
	if err := checkInstanceState("shelve", *server,
		domain.StatusActive, domain.StatusShutoff, domain.StatusPaused, domain.StatusSuspended); err != nil {
		return err
	}
	if server.BootVolume == nil {
		imageMeta := s.snapshotImageMeta(projectID, *server)
		image, err := s.createSnapshotImage(request, *server, server.Name+shelvedImageSuffix, imageMeta, nil)
		if err != nil {
			return err
		}
		s.completeImage(server, image.ID, imageMeta.ContainerFormat)
		server.ShelvedImageID = image.ID
	}
	server.State = domain.StatusShelvedOffloaded
	server.Placed = false
	server.AvailabilityZone = ""
	server.UpdatedAt = s.compute.now().UTC()
	s.compute.recordAction(record, request, domain.ActionShelve)
	return nil
}

func (s *Service) ShelveOffload(request ActionRequest, serverID string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if _, ok := s.find(request.ProjectID, serverID); !ok {
		return ErrServerNotFound
	}
	return ErrShelveOffloadForbidden
}

func (s *Servers) Unshelve(request ActionRequest, serverID string) error {
	projectID := request.ProjectID
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.find(projectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	server := &record.server
	if server.Locked {
		return &LockedError{ServerID: server.ID}
	}
	if err := checkInstanceState("unshelve", *server, shelvedStates...); err != nil {
		return err
	}
	now := s.compute.now().UTC()
	server.UpdatedAt = now
	s.compute.recordAction(record, request, domain.ActionUnshelve)
	if server.ShelvedImageID != "" {
		if _, err := s.images.Get(projectID, server.ShelvedImageID); err != nil {
			server.State = domain.StatusError
			server.Fault = &domain.Fault{
				Code:      404,
				Message:   fmt.Sprintf("Unshelve attempted but the image %s cannot be found.", server.ShelvedImageID),
				CreatedAt: now,
			}
			return nil
		}
	}
	if groupID, ok := s.compute.memberGroupID(serverID); ok && s.compute.groupHostTaken(projectID, groupID, serverID) {
		return nil
	}
	if server.ShelvedImageID != "" {
		_ = s.images.Delete(projectID, server.ShelvedImageID)
		server.ShelvedImageID = ""
	}
	server.State = domain.StatusActive
	server.Placed = true
	server.AvailabilityZone = DefaultAvailabilityZone
	server.LaunchedAt = now
	return nil
}
