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
	flavor, err := s.compute.FindFlavor(request.flavorAccess(), flavorID)
	if err != nil {
		return resizeError("Flavor %s could not be found.", flavorID)
	}
	if flavor.DiskGiB == 0 && server.Flavor.DiskGiB != 0 && server.BootVolume == nil {
		return resizeError("Server disk was unable to be resized because: Resize to zero disk flavor is not allowed.")
	}
	if s.compute.instanceFlavor(flavor.ID).InternalID == server.Flavor.InternalID {
		return resizeError("When resizing, instances must change flavor!")
	}
	if err := s.compute.checkUpsizeQuota(projectID, *server, server.Flavor.Flavor, flavor); err != nil {
		return err
	}
	constraints := newGuestConstraints(s.compute.instanceFlavor(flavor.ID), &imageMeta)
	if err := checkResizeImage(request, constraints, imageMeta, server.BootVolume != nil); err != nil {
		return err
	}

	resetBaseImage(server)
	return s.compute.perform(record, request, domain.ActionResize, taskResizePrep, func() error {
		if s.compute.computeHost.rejection() != "" {
			s.failResize(record, request, flavor)
			return nil
		}
		if err := s.compute.reconnectVolumes(serverID); err != nil {
			s.failVolumeReconnection(record, request, flavor, err)
			return nil
		}
		oldFlavor := server.Flavor
		server.Resize = &domain.ResizeOrigin{FlavorID: server.FlavorID, Flavor: server.Flavor, State: server.Status()}
		server.FlavorID = flavor.ID
		server.Flavor = s.compute.instanceFlavor(flavor.ID)
		server.SetGuestState(server.Resize.State)
		server.State = domain.StatusResized
		server.AutoDiskConfig = autoDiskConfig != nil && *autoDiskConfig
		server.UpdatedAt = s.compute.now().UTC()
		server.LaunchedAt = server.UpdatedAt
		s.compute.recordAction(record, request, domain.ActionResize)
		s.compute.recordResizeMigration(request, *server, oldFlavor, s.newID())
		record.deactivateShares()
		return nil
	}, func() error {
		s.failResize(record, request, flavor)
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

func (s *Servers) failResize(record *serverRecord, request ActionRequest, flavor domain.Flavor) {
	s.recordFailedResize(record, request, flavor)
	failMigrateEvents(record, "resize")
	s.compute.recordFault(record, moveFault(ErrNoValidHost))
}

func (s *Servers) recordFailedResize(record *serverRecord, request ActionRequest, flavor domain.Flavor) {
	server := record.server
	s.compute.recordFailedMove(record, request, domain.ActionResize, domain.Migration{
		UUID: s.newID(), Type: domain.MigrationTypeResize,
		SourceCompute: ComputeHost, SourceNode: ComputeHost,
		OldFlavorInternalID: server.Flavor.InternalID,
		NewFlavorInternalID: s.compute.instanceFlavor(flavor.ID).InternalID,
	})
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
			if err := s.reconnectVolumes(serverID); err != nil {
				s.failAction(record, request, action, volumeReconnectionFault(err))
				return nil
			}
			server.FlavorID = server.Resize.FlavorID
			server.Flavor = server.Resize.Flavor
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

// reconnectVolumes gives each volume of a moved server a new attachment, also
// when the server stays on its host. A resize and its revert move the server,
// and a confirmation does not.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L6402
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L5672
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L6461-L6480
func (s *Service) reconnectVolumes(serverID string) error {
	if s.attachments == nil {
		return nil
	}
	if err := s.attachments.ReconnectRefusal(serverID); err != nil {
		return err
	}
	return s.attachments.ReplaceAttachments(serverID, false)
}

func volumeReconnectionFault(err error) domain.Fault {
	return domain.Fault{
		Code: http.StatusBadRequest, Message: (&VolumeInputError{Reason: err.Error()}).Error(),
		Exception: "InvalidInput",
	}
}

// failVolumeReconnection leaves the server in ERROR with its old flavor,
// because the source host fails before it hands the server over.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L6373-L6427
func (s *Servers) failVolumeReconnection(
	record *serverRecord, request ActionRequest, flavor domain.Flavor, err error,
) {
	fault := volumeReconnectionFault(err)
	s.recordFailedResize(record, request, flavor)
	setEvents(record, fault.Message,
		eventMigrateServer, eventColdMigrate, "compute_prep_resize", "compute_resize_instance")
	s.compute.failServer(record, fault)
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
