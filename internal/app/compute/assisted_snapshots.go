package compute

import (
	"errors"
	"fmt"
	"slices"

	computedomain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrVolumeMappingNotFound    = errors.New("no server has the volume attached")
	ErrVolumeMappingMultiattach = errors.New("several servers have the volume attached")
)

// InstanceError carries Nova's message for an instance that refuses a request.
type InstanceError struct {
	Message string
}

func (e *InstanceError) Error() string { return e.Message }

// CheckAssistedSnapshot checks the server that has the volume attached, in any
// project, before Nova would cast the snapshot call to its compute host.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6121-L6169
func (a *Attachments) CheckAssistedSnapshot(volumeID, method string, merge bool) error {
	a.compute.mu.RLock()
	defer a.compute.mu.RUnlock()

	var holder *serverRecord
	for _, record := range a.compute.servers {
		attached := record.attachments(
			a.volumes.ListAttachments(record.server.ID), a.volumes.OrphanedAttachments(record.server.ID)...)
		if !slices.ContainsFunc(attached, func(item volumedomain.Attachment) bool {
			return item.VolumeID == volumeID
		}) {
			continue
		}
		// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/block_device.py#L310-L320
		if holder != nil {
			return ErrVolumeMappingMultiattach
		}
		holder = record
	}
	if holder == nil {
		return ErrVolumeMappingNotFound
	}
	server := holder.server
	switch {
	case !server.Placed:
		return &InstanceError{Message: fmt.Sprintf("Instance %s is not ready", server.ID)}
	case server.TaskState != "":
		return instanceStateError(server.ID, "task_state", server.TaskState, method)
	case merge && server.Status() != computedomain.StatusActive:
		return instanceStateError(server.ID, "vm_state", vmState(server.Status()), method)
	}
	return nil
}

func instanceStateError(serverID, attribute, state, method string) error {
	return &InstanceError{Message: fmt.Sprintf(
		"Instance %s in %s %s. Cannot %s while the instance is in this state.",
		serverID, attribute, state, method,
	)}
}
