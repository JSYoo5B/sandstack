package compute

import (
	"errors"
	"net/http"
	"slices"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	taskSoftDeleting = "soft-deleting"
	taskRestoring    = "restoring"

	restoreOperation = "restore"
)

// WithReclaimInterval keeps deleted servers in SOFT_DELETED for the interval,
// as Nova's reclaim_instance_interval does. Zero deletes them at once.
func (s *Servers) WithReclaimInterval(interval time.Duration) *Servers {
	s.reclaimInterval = interval
	return s
}

// QueueDelete soft-deletes a server that has run on the compute host when a
// reclaim interval is set, and deletes it otherwise.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/servers.py#L944-L957
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2473-L2660
func (s *Servers) QueueDelete(request ActionRequest, serverID string) error {
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.find(request.ProjectID, serverID)
	if !ok || s.reclaimInterval <= 0 || record.server.LaunchedAt.IsZero() {
		return s.delete(request, serverID)
	}
	if err := request.checkLock(record.server); err != nil {
		return err
	}
	server := &record.server
	if !server.Placed || s.compute.computeHost.down() {
		return s.softDeleteLocally(record, request)
	}
	record.softDeletedAt = s.compute.now().UTC()
	if deleteInProgress(record) {
		return nil
	}
	reverting := record.holds(domain.ActionRevertResize)
	record.abandonHeld()
	if server.Status() == domain.StatusResized && !reverting {
		s.compute.recordAction(record, request, domain.ActionConfirmResize)
		s.compute.closeResizeMigration(serverID, domain.MigrationStatusConfirmed)
		server.State, server.Resize = server.Resize.State, nil
	}
	if server.PendingImageID != "" {
		s.dropImage(server.ProjectID, server.PendingImageID)
		server.PendingImageID, server.TaskState = "", ""
		s.compute.abandonHeldImage(record, true)
	}
	if server.Status() == domain.StatusShelved && server.ShelvedImageID != "" {
		s.dropShelvedImage(request, server.ShelvedImageID)
		server.ShelvedImageID = ""
	}
	finish := func() error {
		s.compute.recordAction(record, request, domain.ActionDelete)
		setEvents(record, "", eventSoftDelete)
		server.ClearFault()
		server.SetGuestState(domain.StatusSoftDeleted)
		server.TaskState, server.Resize = "", nil
		server.UpdatedAt = s.compute.now().UTC()
		return nil
	}
	fail := func() error {
		s.compute.recordAction(record, request, domain.ActionDelete)
		setEvents(record, heldActionFailure, eventSoftDelete)
		server.UpdatedAt = s.compute.now().UTC()
		s.compute.recordFault(record, domain.Fault{
			Code: http.StatusInternalServerError, Message: heldActionFailure, Exception: "NovaException",
		})
		return nil
	}
	return s.compute.perform(record, request, domain.ActionDelete, taskSoftDeleting, finish, fail)
}

// softDeleteLocally destroys the server as a delete does. Its record keeps the
// SOFT_DELETED state that the API service sets first.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2738-L2799
func (s *Servers) softDeleteLocally(record *serverRecord, request ActionRequest) error {
	err := s.delete(request, record.server.ID)
	if errors.Is(err, ErrPortDeallocation) {
		record.server.TaskState = taskSoftDeleting
	}
	if gone, ok := s.compute.deleted[record.server.ID]; ok && err == nil {
		gone.server.State = domain.StatusSoftDeleted
	}
	return err
}

// Restore returns a soft-deleted server to ACTIVE if the quota of its project
// and user still has room for it.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2822-L2859
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3658-L3684
func (s *Servers) Restore(request ActionRequest, serverID string) error {
	s.allocation.Lock()
	defer s.allocation.Unlock()
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	server := &record.server
	if err := request.checkLock(*server); err != nil {
		return err
	}
	if err := checkInstanceState(restoreOperation, *server, domain.StatusSoftDeleted); err != nil {
		return err
	}
	if _, err := s.compute.instanceQuota(server.ProjectID, server.UserID, server.Flavor.Flavor, 1, 1); err != nil {
		return err
	}
	record.softDeletedAt = time.Time{}
	return s.compute.perform(record, request, domain.ActionRestore, taskRestoring, func() error {
		if s.compute.failUnboundPowerOn(record, request, domain.ActionRestore) {
			return nil
		}
		record.guestGone = false
		s.compute.recordAction(record, request, domain.ActionRestore)
		server.SetGuestState(domain.StatusActive)
		server.TaskState = ""
		server.UpdatedAt = s.compute.now().UTC()
		return nil
	}, nil)
}

// ReclaimDeleted deletes the servers that have been SOFT_DELETED for longer
// than the reclaim interval, with the administrator context of Nova's periodic
// task and without an action record. A port that Networking refuses to delete
// leaves the server in ERROR, where the task no longer finds it.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L11132-L11158
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3138-L3167
func (s *Servers) ReclaimDeleted() {
	if s.reclaimInterval <= 0 {
		return
	}
	// Every request to any service calls this, so do not take the write lock
	// unless a server is due.
	if !s.anyReclaimable() {
		return
	}
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	if s.compute.computeHost.down() {
		return
	}
	now := s.compute.now().UTC()
	for _, record := range s.compute.sortedRecords() {
		server := &record.server
		if !s.reclaimable(record, now) {
			continue
		}
		request := ActionRequest{ProjectID: server.ProjectID, Admin: true}
		kept, err := s.deallocatePorts(request, server.ID, s.devicePorts(server.ProjectID, server.ID, server.Ports))
		if err != nil {
			server.Ports, server.State, server.UpdatedAt = kept, domain.StatusError, now
			continue
		}
		actions := slices.Clone(record.actions)
		if s.remove(record, request, server.ID) == nil {
			s.compute.deleted[server.ID].actions = actions
		}
	}
}

func (s *Servers) anyReclaimable() bool {
	s.compute.mu.RLock()
	defer s.compute.mu.RUnlock()

	now := s.compute.now().UTC()
	for _, record := range s.compute.servers {
		if s.reclaimable(record, now) {
			return true
		}
	}
	return false
}

func (s *Servers) reclaimable(record *serverRecord, now time.Time) bool {
	return record.softDeleted() && record.server.TaskState == "" &&
		(record.softDeletedAt.IsZero() || now.Sub(record.softDeletedAt) > s.reclaimInterval)
}

func (r *serverRecord) softDeleted() bool {
	return r.server.Status() == domain.StatusSoftDeleted
}
