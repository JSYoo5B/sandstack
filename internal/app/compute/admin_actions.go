package compute

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var ErrServerWithoutHost = errors.New("the server has no compute host")

// ResetState forces a server to the target status in any state, ignoring the
// lock, and abandons its pending task and resize.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/admin_actions.py#L77-L101
func (s *Servers) ResetState(request ActionRequest, serverID string, target domain.Status) error {
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	server := &record.server
	imageHeld := server.PendingImageID != ""
	changed := server.Status() != target || server.TaskState != ""
	if imageHeld {
		s.dropImage(server.ProjectID, server.PendingImageID)
		server.PendingImageID = ""
	}
	server.State = target
	record.held, server.TaskState = nil, ""
	s.compute.strandClaim(*server)
	server.Resize = nil
	if target == domain.StatusActive {
		server.ClearFault()
	}
	if imageHeld {
		s.compute.abandonHeldImage(record, true)
	}
	if changed {
		server.UpdatedAt = s.compute.now().UTC()
	}
	s.compute.recordAction(record, request, domain.ActionResetState)
	return nil
}

// InjectNetworkInfo accepts Nova's injectNetworkInfo action, which changes
// nothing that the API shows.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5224-L5227
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/rpcapi.py#L61-L77
func (s *Service) InjectNetworkInfo(request ActionRequest, serverID string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()

	record, ok := s.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	if err := request.checkLock(record.server); err != nil {
		return err
	}
	if !record.server.Placed {
		return ErrServerWithoutHost
	}
	return nil
}
