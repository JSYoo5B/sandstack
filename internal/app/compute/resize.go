package compute

import (
	"errors"
	"fmt"
	"net/http"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const gibibyte = 1 << 30

var ErrInvalidResize = errors.New("the resize request is invalid")

const zeroDiskFlavorMessage = "Only volume-backed servers are allowed for flavors with zero disk."

var ErrZeroDiskFlavor = errors.New(zeroDiskFlavorMessage)

// ResizeError carries Nova's message for a resize rejected with 400.
type ResizeError struct {
	Message string
}

func (e *ResizeError) Error() string { return e.Message }

func (e *ResizeError) Unwrap() error { return ErrInvalidResize }

// LockedError carries Nova's message for an action on a locked server.
type LockedError struct {
	ServerID string
}

func (e *LockedError) Error() string { return fmt.Sprintf("Instance %s is locked", e.ServerID) }

func (e *LockedError) Unwrap() error { return ErrServerLocked }

func resizeError(format string, args ...any) error {
	return &ResizeError{Message: fmt.Sprintf(format, args...)}
}

// Resize moves an active or stopped server to another flavor and leaves it
// waiting for confirmation. A nil autoDiskConfig keeps the request silent
// about disk partitioning.
func (s *Servers) Resize(request ActionRequest, serverID, flavorID string, autoDiskConfig *bool) error {
	projectID := request.ProjectID
	s.allocation.Lock()
	defer s.allocation.Unlock()
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.find(projectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	if err := refuseAccelerators(record.server.Flavor); err != nil {
		return err
	}
	server := &record.server
	if err := request.checkLock(*server); err != nil {
		return err
	}
	if err := checkLaunchedState("resize", *server, domain.StatusActive, domain.StatusShutoff); err != nil {
		return err
	}
	if !server.Placed {
		return &NotReadyError{ServerID: serverID}
	}
	if s.compute.computeHost.down() {
		return ErrServiceUnavailable
	}
	imageMeta := s.snapshotImageMeta(projectID, *server)
	if autoDiskConfig != nil && *autoDiskConfig && autoDiskConfigDisabled(imageMeta.Properties) {
		return resizeError("Requested image %s has automatic disk resize disabled.",
			imageMeta.Properties[baseImageRefProperty])
	}
	newFlavor, err := s.compute.findInstanceFlavor(request.flavorAccess(), flavorID)
	if err != nil {
		return resizeError("Flavor %s could not be found.", flavorID)
	}
	if err := refuseAccelerators(newFlavor); err != nil {
		return err
	}
	flavor := newFlavor.Flavor
	if flavor.DiskGiB == 0 && server.Flavor.DiskGiB != 0 && server.BootVolume == nil {
		return resizeError("Server disk was unable to be resized because: Resize to zero disk flavor is not allowed.")
	}
	if newFlavor.InternalID == server.Flavor.InternalID {
		return resizeError("When resizing, instances must change flavor!")
	}
	if err := s.compute.checkUpsizeQuota(projectID, *server, server.Flavor.Flavor, flavor); err != nil {
		return err
	}
	constraints := newGuestConstraints(newFlavor, &imageMeta)
	if err := checkResizeImage(request, constraints, imageMeta, server.BootVolume != nil); err != nil {
		return err
	}
	if err := checkResizeTPM(newGuestConstraints(server.Flavor, &imageMeta), constraints); err != nil {
		return err
	}

	resetBaseImage(server)
	return s.compute.perform(record, request, domain.ActionResize, taskResizePrep, func() error {
		if fault := constraints.of(guestImage{name: imageMeta.Name}).schedulingFault(); fault != nil {
			s.recordFailedResize(record, request, newFlavor)
			failMigrateEvents(record, fault.Message)
			s.compute.recordFault(record, *fault)
			return nil
		}
		if s.compute.computeHost.rejection() != "" {
			s.failResize(record, request, newFlavor)
			return nil
		}
		if shrinksLocalDisk(*server, flavor) {
			s.refuseDiskShrink(record, request, newFlavor)
			return nil
		}
		if record.guestGone {
			s.failResizeWithoutGuest(record, request, newFlavor)
			return nil
		}
		if err := s.compute.renewVolumes(record, true); err != nil {
			s.failVolumeReconnection(record, request, newFlavor, err)
			return nil
		}
		oldFlavor := server.Flavor
		server.Resize = &domain.ResizeOrigin{FlavorID: server.FlavorID, Flavor: server.Flavor, State: server.Status()}
		server.FlavorID = flavor.ID
		server.Flavor = newFlavor
		s.compute.resizeLocalDisks(server, oldFlavor.Flavor)
		server.SetGuestState(server.Resize.State)
		server.State = domain.StatusResized
		server.AutoDiskConfig = autoDiskConfig != nil && *autoDiskConfig
		server.UpdatedAt = s.compute.now().UTC()
		server.LaunchedAt = server.UpdatedAt
		record.sourceClaim, record.claim = record.claim, hostClaim{}
		s.compute.recordAction(record, request, domain.ActionResize)
		s.compute.recordResizeMigration(request, *server, oldFlavor, s.newID())
		record.deactivateShares()
		return nil
	}, func() error {
		s.failResize(record, request, newFlavor)
		return nil
	})
}

// checkResizeImage compares the new flavor with the image properties the server
// kept. They hold neither the name nor the size of the image.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4532-L4558
func checkResizeImage(
	request ActionRequest, constraints guestConstraints, meta domain.ImageMeta, volumeBacked bool,
) error {
	flavor := constraints.flavor
	if volumeBacked {
		if err := constraints.checkGuestSettings(); err != nil {
			return err
		}
	} else if option, ok := meta.Properties["img_config_drive"]; ok && option != "optional" && option != "mandatory" {
		return ErrImageConfigDrive
	}
	if flavor.RAMMiB < meta.MinRAMMiB {
		return resizeError("Flavor's memory is too small for requested image.")
	}
	if volumeBacked {
		return nil
	}
	if err := constraints.checkPackedRing(); err != nil {
		return err
	}
	if flavor.DiskGiB == 0 && !request.Admin {
		return ErrZeroDiskFlavor
	}
	if flavor.DiskGiB != 0 && meta.MinDiskGiB > flavor.DiskGiB {
		return resizeError("Flavor's disk is smaller than the minimum size specified in image metadata. "+
			"Flavor disk is %d bytes, minimum size is %d bytes.",
			flavor.DiskGiB*gibibyte, meta.MinDiskGiB*gibibyte)
	}
	return constraints.checkGuestSettings()
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L919-L952
func (c guestConstraints) checkGuestSettings() error {
	if err := c.checkGuestDevices(nil); err != nil {
		return err
	}
	if _, err := c.numaConstraints(); err != nil {
		return err
	}
	return c.checkPCIAliases()
}

func (s *Servers) failResize(record *serverRecord, request ActionRequest, flavor domain.InstanceFlavor) {
	s.recordFailedResize(record, request, flavor)
	failMigrateEvents(record, noHostFor("resize"))
	s.compute.recordFault(record, moveFault(ErrNoValidHost))
}

func (s *Servers) recordFailedResize(record *serverRecord, request ActionRequest, flavor domain.InstanceFlavor) {
	server := record.server
	s.compute.recordFailedMove(record, request, domain.ActionResize, domain.Migration{
		UUID: s.newID(), Type: domain.MigrationTypeResize,
		SourceCompute: ComputeHost, SourceNode: ComputeHost,
		OldFlavorInternalID: server.Flavor.InternalID,
		NewFlavorInternalID: flavor.InternalID,
	})
	record.claim.returned()
}

// ConfirmResize keeps the new flavor and returns the server to the power
// state it had before the resize.
func (s *Service) ConfirmResize(request ActionRequest, serverID string) error {
	return s.finishResize(request, serverID, "confirmResize", domain.ActionConfirmResize, false)
}

// RevertResize restores the original flavor and state.
func (s *Service) RevertResize(request ActionRequest, serverID string) error {
	return s.finishResize(request, serverID, "revertResize", domain.ActionRevertResize, true)
}

func (s *Service) finishResize(request ActionRequest, serverID, method, action string, revert bool) error {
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
	if err := checkInstanceState(method, *server, domain.StatusResized); err != nil {
		return err
	}
	if record.holds(domain.ActionConfirmResize) {
		return ErrNotResized
	}
	if !revert && s.computeHost.down() {
		return ErrServiceUnavailable
	}
	taskState := ""
	if revert {
		if err := s.checkRevertQuota(request.ProjectID, *server); err != nil {
			return err
		}
		taskState = taskResizeReverting
	}
	return s.perform(record, request, action, taskState, func() error {
		migrationStatus := domain.MigrationStatusConfirmed
		if revert {
			if err := s.renewVolumes(record, true); err != nil {
				s.failAction(record, request, action, volumeRenewalFault(err))
				return nil
			}
			record.revertClaim()
			resized := server.Flavor.Flavor
			server.FlavorID = server.Resize.FlavorID
			server.Flavor = server.Resize.Flavor
			s.resizeLocalDisks(server, resized)
			migrationStatus = domain.MigrationStatusReverted
		}
		server.SetGuestState(server.Resize.State)
		server.Resize = nil
		s.closeResizeMigration(serverID, migrationStatus)
		server.UpdatedAt = s.now().UTC()
		if revert {
			server.LaunchedAt = server.UpdatedAt
		}
		s.recordAction(record, request, action)
		return nil
	}, nil)
}

// failVolumeReconnection leaves the server in ERROR with its old flavor,
// because the source host fails before it hands the server over.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L6373-L6427
func (s *Servers) failVolumeReconnection(
	record *serverRecord, request ActionRequest, flavor domain.InstanceFlavor, err error,
) {
	fault := volumeRenewalFault(err)
	s.failMigratingResize(record, request, flavor, fault.Message)
	s.compute.failServer(record, fault)
}

// failMigratingResize records a resize that failed on the source host, after
// the scheduler chose a destination.
func (s *Servers) failMigratingResize(
	record *serverRecord, request ActionRequest, flavor domain.InstanceFlavor, failure string,
) {
	s.recordFailedResize(record, request, flavor)
	setEvents(record, failure,
		eventMigrateServer, eventColdMigrate, "compute_prep_resize", "compute_resize_instance")
}

// shrinksLocalDisk compares the flavors only. Nova also sums the ephemeral
// disks of the boot request, but it reads them from driver block devices, which
// lack the type it selects them by, so the sum is always zero.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L12735-L12753
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/block_device.py#L432-L437
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/block_device.py#L306-L345
func shrinksLocalDisk(server domain.Server, flavor domain.Flavor) bool {
	return (flavor.DiskGiB < server.Flavor.DiskGiB && server.BootVolume == nil) ||
		flavor.EphemeralGiB < server.Flavor.EphemeralGiB
}

// refuseDiskShrink fails the resize before the guest is powered off, so the
// server keeps its state, its flavor and its volume attachments.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L6365-L6396
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L11487-L11499
func (s *Servers) refuseDiskShrink(record *serverRecord, request ActionRequest, flavor domain.InstanceFlavor) {
	const failure = "Resize error: Unable to resize disk down."
	s.failMigratingResize(record, request, flavor, failure)
	s.compute.recordFault(record, domain.Fault{
		Code: http.StatusInternalServerError, Message: failure, Exception: "ResizeError",
	})
}

func checkInstanceState(method string, server domain.Server, allowed ...domain.Status) error {
	if status := server.Status(); !slices.Contains(allowed, status) {
		return &InvalidStateError{Message: fmt.Sprintf(
			"Cannot '%s' instance %s while it is in vm_state %s", method, server.ID, vmState(status))}
	}
	if server.TaskState != "" {
		return &InvalidStateError{Message: fmt.Sprintf(
			"Cannot '%s' instance %s while it is in task_state %s", method, server.ID, server.TaskState)}
	}
	return nil
}

func vmState(status domain.Status) string {
	switch status {
	case domain.StatusBuild:
		return "building"
	case domain.StatusShutoff:
		return "stopped"
	case domain.StatusResized:
		return "resized"
	case domain.StatusRescued:
		return "rescued"
	case domain.StatusSoftDeleted:
		return "soft-delete"
	default:
		return string(status)
	}
}
