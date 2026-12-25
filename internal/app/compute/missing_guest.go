package compute

import (
	"fmt"
	"net/http"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	networkdomain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// needsGuest tells whether libvirt looks the guest up for the action. Powering
// on creates it instead, and powering off accepts that it is gone.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L4110-L4121
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L4309-L4316
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L4505-L4507
func needsGuest(action, taskState string) bool {
	switch action {
	case domain.ActionPause, domain.ActionUnpause, domain.ActionSuspend:
		return true
	}
	return taskState == taskRebooting
}

// failWithoutGuest fails an action on a server whose guest a refused offload
// destroyed. Nova records no fault for an instance that is not found, also when
// the action puts the server in ERROR.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L192-L216
func (s *Service) failWithoutGuest(record *serverRecord, request ActionRequest, action string) {
	s.recordAction(record, request, action)
	setEvents(record, guestNotFound(record.server), actionEventNames[action]...)
	record.server.UpdatedAt = s.now().UTC()
	if action == domain.ActionReboot {
		// Only a reboot saves the power state it finds before it fails.
		record.server.PowerState = domain.PowerNoState
	}
	if slices.Contains(actionsFailingToError, action) {
		record.server.State = domain.StatusError
	}
}

func guestNotFound(server domain.Server) string {
	return "Instance " + server.ID + " could not be found."
}

// failResizeWithoutGuest leaves the server in ERROR. Nova unplugs the ports
// before it looks the guest up, and an unbound port already fails there.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L12779-L12787
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/vif.py#L879-L922
func (s *Servers) failResizeWithoutGuest(
	record *serverRecord, request ActionRequest, flavor domain.InstanceFlavor,
) {
	if s.compute.hasUnboundPort(record.server) {
		const failure = "Unplug VIF failed because of unexpected vif_type=" + networkdomain.VIFTypeUnbound
		s.failMigratingResize(record, request, flavor, failure)
		s.compute.failServer(record, domain.Fault{
			Code: http.StatusInternalServerError, Message: failure, Exception: "InternalError",
		})
		return
	}
	s.failMigratingResize(record, request, flavor, guestNotFound(record.server))
	record.server.State = domain.StatusError
}

// loseImage ends the snapshot of a server without its guest. Nova takes the
// server for one deleted meanwhile: it deletes the image, records no failure and
// leaves the task state.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4642-L4700
func (s *Servers) loseImage(record *serverRecord, imageID string) {
	server := &record.server
	s.dropImage(server.ProjectID, imageID)
	server.PendingImageID = ""
	server.PowerState = domain.PowerNoState
	if server.TaskState == domain.TaskImageSnapshotPending {
		server.TaskState = domain.TaskImageSnapshot
	}
	server.UpdatedAt = s.compute.now().UTC()
}

// guestNotRunning is the fault of a shelve that finds no guest to snapshot, and
// of a crash dump of a guest that is shut down.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L3213-L3216
func guestNotRunning(server domain.Server) domain.Fault {
	return domain.Fault{Code: http.StatusBadRequest, Message: "Instance " + server.ID + " is not running."}
}

// failPasswordWithoutGuest returns the refusal that the API passes on.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4808-L4817
func (s *Service) failPasswordWithoutGuest(record *serverRecord, request ActionRequest) error {
	failure := fmt.Sprintf(
		"Failed to set admin password on %[1]s because instance %[1]s is not running", record.server.ID)
	s.failAction(record, request, domain.ActionChangePassword, domain.Fault{
		Code: http.StatusInternalServerError, Message: failure, Exception: "InstancePasswordSetFailed",
	})
	return &InvalidStateError{Message: failure}
}
