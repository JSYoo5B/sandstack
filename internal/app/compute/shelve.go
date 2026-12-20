package compute

import (
	"fmt"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const shelvedImageSuffix = "-shelved"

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
	if err := request.checkLock(*server); err != nil {
		return err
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

	record, ok := s.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	return checkInstanceState("shelveOffload", record.server, domain.StatusShelved)
}

func (s *Servers) Unshelve(request ActionRequest, serverID string) error {
	return s.unshelve(request, serverID, nil)
}

// UnshelveToZone unshelves a server into the requested availability zone.
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4778-L4799
func (s *Servers) UnshelveToZone(request ActionRequest, serverID, zone string) error {
	return s.unshelve(request, serverID, &zone)
}

func (s *Servers) unshelve(request ActionRequest, serverID string, zone *string) error {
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
	if err := checkInstanceState("unshelve", *server, shelvedStates...); err != nil {
		return err
	}
	if zone != nil {
		if err := s.compute.checkAvailabilityZone(*zone); err != nil {
			return err
		}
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
