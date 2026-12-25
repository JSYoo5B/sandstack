package compute

import (
	"errors"
	"fmt"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var ErrBuildNotPending = errors.New("the server build cannot change to the requested outcome")

const (
	noValidHostMessage  = "No valid host was found. "
	buildFailureMessage = "No valid host was found. There are not enough hosts available."
)

// SetHoldBuilds keeps servers created afterwards in BUILD until FinishBuild.
func (s *Service) SetHoldBuilds(enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.holdBuilds = enabled
}

// awaitsBuild tells whether a held build can still finish. Nova's scheduler and
// compute service go on when an administrator resets the state before the
// compute service takes the build, because that expects the task state to be
// scheduling or none.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2508-L2520
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/scheduler/utils.py#L992-L997
func (r *serverRecord) awaitsBuild() bool {
	switch r.server.State {
	case domain.StatusBuild, domain.StatusActive, domain.StatusError:
		return r.building
	}
	return false
}

// FinishBuild completes a held build as ACTIVE or fails it as ERROR with a
// fault. Repeating the same outcome succeeds without changes.
func (s *Servers) FinishBuild(serverID string, failed bool) error {
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.servers[serverID]
	if !ok {
		return ErrServerNotFound
	}
	server := &record.server
	if !record.awaitsBuild() {
		target := domain.StatusActive
		if failed {
			target = domain.StatusError
		}
		if server.Status() == target {
			return nil
		}
		return ErrBuildNotPending
	}
	record.building = false
	now := s.compute.now().UTC()
	groupID, grouped := s.compute.memberGroupID(serverID)
	if grouped && !record.forced {
		s.compute.scheduleBatch(record, groupID)
	}
	server.State = domain.StatusActive
	server.UpdatedAt = now
	rejection := s.compute.computeHost.buildRejection(record.forced)
	taken := grouped && record.forced && s.compute.groupHostTaken(groupID, serverID)
	if (failed || record.unplaceable) && rejection == "" {
		rejection = buildFailureMessage
	}
	if rejection != "" {
		s.releasePorts(server.ProjectID, serverID, server.Ports)
		server.Ports = nil
		server.State = domain.StatusError
		server.Fault = &domain.Fault{
			Code: 500, Message: rejection, CreatedAt: now, Exception: "NoValidHost",
		}
		finishHeldBuild(record, rejection, now)
		return nil
	}
	finishHeldBuild(record, "", now)
	server.AvailabilityZone = s.compute.hostZone()
	if taken {
		record.claimAborted = true
		s.releasePorts(server.ProjectID, serverID, server.Ports)
		server.Ports = nil
		server.State = domain.StatusError
		server.Fault = serverBuild{violation: true, failure: groupViolationMessage}.fault(true, now)
		return nil
	}
	mappings := serverVolumeMappings(*server)
	failure := namingFailure(server.ImageMeta, serverGuestDevices(*server), mappings)
	unnamed := failure != ""
	if !unnamed {
		failure = s.prepareVolumes(server.ProjectID, server.UserID, serverID, &mappings)
	}
	if failure != "" {
		record.retained = s.releaseVolumes(server.ProjectID, serverID, &mappings, false)
		if unnamed {
			forgetDataDevices(record.retained, server.RootDevice())
		}
	}
	server.AttachedVolumes, server.PendingVolumes = mappings.attached, mappings.pending
	if failure != "" {
		record.claimAborted = true
		s.releasePorts(server.ProjectID, serverID, server.Ports)
		server.Ports = nil
		server.State = domain.StatusError
		server.Fault = &domain.Fault{
			Code:      500,
			Message:   fmt.Sprintf("Build of instance %s aborted: %s", serverID, failure),
			CreatedAt: now,
			Exception: "BuildAbortException",
		}
		return nil
	}
	server.SetGuestState(domain.StatusActive)
	server.Placed = true
	server.LaunchedAt = now
	applyImageConfigDrive(server)
	return nil
}
