package compute

import (
	"errors"
	"fmt"
	"net/http"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	networkdomain "github.com/JSYoo5B/sandstack/internal/domain/network"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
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
	if err := record.refuseShares(); err != nil {
		return err
	}
	if err := record.refuseTPM("shelve"); err != nil {
		return err
	}
	server := &record.server
	if err := request.checkLock(*server); err != nil {
		return err
	}
	if err := checkLaunchedState("shelve", *server,
		domain.StatusActive, domain.StatusShutoff, domain.StatusPaused, domain.StatusSuspended); err != nil {
		return err
	}
	resetBaseImage(server)
	var imageID, containerFormat string
	if server.BootVolume == nil {
		imageMeta := s.snapshotImageMeta(projectID, *server)
		image, err := s.queueSnapshot(request,
			snapshotTemplate(request, *server, server.Name+shelvedImageSuffix, imageMeta, nil))
		if err != nil {
			s.compute.strandShelve(record, request)
			return err
		}
		imageID, containerFormat = image.ID, imageMeta.ContainerFormat
	}
	return s.compute.perform(record, request, domain.ActionShelve, taskShelving, func() error {
		if imageID != "" && record.guestGone {
			s.compute.failAction(record, request, domain.ActionShelve, guestNotRunning(*server))
			return nil
		}
		if imageID != "" {
			if _, err := s.images.AdminGet(imageID); err != nil {
				s.compute.failAction(record, request, domain.ActionShelve, shelvedImageGone(imageID))
				return nil
			}
			s.completeImage(server, imageID, containerFormat)
			server.ShelvedImageID = imageID
			server.SetGuestState(domain.StatusShelved)
		}
		return s.offload(record, request, domain.ActionShelve)
	}, nil)
}

// offload releases the server's host. Nova unbinds the ports and destroys the
// guest before it renews the volume attachments. When Cinder refuses one, the
// server keeps the state it had before: SHELVED once its image is uploaded.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L7252-L7422
func (s *Servers) offload(record *serverRecord, request ActionRequest, action string) error {
	server := &record.server
	if err := s.networks.RebindDevicePorts(server.ProjectID, server.ID, ""); err != nil {
		return err
	}
	record.guestGone = true
	if err := s.compute.renewVolumes(record, false); err != nil {
		s.compute.failAction(record, request, action, volumeRenewalFault(err))
		return nil
	}
	record.retained = record.attachments(s.volumes.ListAttachments(server.ID))
	record.claim, record.guestGone = hostClaim{}, false
	server.SetGuestState(domain.StatusShelvedOffloaded)
	server.Placed = false
	server.AvailabilityZone = ""
	server.UpdatedAt = s.compute.now().UTC()
	s.compute.recordAction(record, request, action)
	return nil
}

// shelvedImageGone is the fault of a shelve whose image was deleted before the
// upload. The server is not shelved.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L3355-L3363
func shelvedImageGone(imageID string) domain.Fault {
	return domain.Fault{
		Code: http.StatusNotFound, Message: fmt.Sprintf("Image %s could not be found.", imageID),
		Exception: "ImageNotFound",
	}
}

// strandShelve leaves the server shelving, because Nova saves the task state and
// starts the action before it creates the image, and undoes neither.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4697-L4727
func (s *Service) strandShelve(record *serverRecord, request ActionRequest) {
	record.server.TaskState = taskShelving
	record.server.UpdatedAt = s.now().UTC()
	s.recordAction(record, request, domain.ActionShelve)
	record.actions[len(record.actions)-1].Events = nil
}

// ShelveOffload offloads a server that an earlier shelve left SHELVED.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4733-L4751
func (s *Servers) ShelveOffload(request ActionRequest, serverID string) error {
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	if err := request.checkLock(record.server); err != nil {
		return err
	}
	if err := checkInstanceState("shelveOffload", record.server, domain.StatusShelved); err != nil {
		return err
	}
	return s.compute.perform(record, request, domain.ActionShelveOffload, taskOffloading, func() error {
		return s.offload(record, request, domain.ActionShelveOffload)
	}, nil)
}

var ErrUnshelveHostForbidden = errors.New("unshelving to a host is not allowed")

type UnshelveHostZoneError struct {
	Zone string
}

func (e *UnshelveHostZoneError) Error() string {
	return fmt.Sprintf(`Host "%s" is not in the availability zone "%s".`, ComputeHost, e.Zone)
}

// ServerUnshelve carries the optional destination of an unshelve. SetZone
// with an empty Zone removes the server's availability zone pin. EmptyZone
// tells an empty zone name, which no host is in, from no zone.
type ServerUnshelve struct {
	SetZone       bool
	EmptyZone     bool
	Zone          string
	Host          string
	AuthorizeHost func() bool
}

func (s *Servers) Unshelve(request ActionRequest, serverID string) error {
	return s.unshelve(request, serverID, ServerUnshelve{})
}

// UnshelveTo unshelves a server into the requested zone or onto the
// requested host.
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4697-L4776
func (s *Servers) UnshelveTo(request ActionRequest, serverID string, destination ServerUnshelve) error {
	return s.unshelve(request, serverID, destination)
}

func (s *Servers) unshelve(request ActionRequest, serverID string, destination ServerUnshelve) error {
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
	if err := checkUnshelveOffloaded(*server, destination); err != nil {
		return err
	}
	zone, err := s.checkUnshelveDestination(*server, destination)
	if err != nil {
		return err
	}
	server.RequestedZone = zone
	return s.compute.perform(record, request, domain.ActionUnshelve, taskUnshelving, func() error {
		now := s.compute.now().UTC()
		server.UpdatedAt = now
		s.compute.recordAction(record, request, domain.ActionUnshelve)
		if server.Status() == domain.StatusShelved {
			s.startShelved(record, request)
			return nil
		}
		if server.ShelvedImageID != "" {
			if _, err := s.images.Get(projectID, server.ShelvedImageID); err != nil {
				server.State = domain.StatusError
				server.Fault = &domain.Fault{
					Code:      404,
					Message:   fmt.Sprintf("Unshelve attempted but the image %s cannot be found.", server.ShelvedImageID),
					CreatedAt: now,
				}
				setEvents(record, fmt.Sprintf("Error during unshelve instance %s: %s", serverID, server.Fault.Message),
					eventImageInfo)
				return nil
			}
		}
		if groupID, ok := s.compute.memberGroupID(serverID); ok && s.compute.groupHostTaken(groupID, serverID) {
			var names []string
			if server.ShelvedImageID != "" {
				names = []string{eventImageInfo}
			}
			setEvents(record, buildFailureMessage, append(names, eventScheduling)...)
			return nil
		}
		rejection := s.compute.computeHost.rejection()
		if rejection != "" && server.Status() == domain.StatusShelvedOffloaded {
			var names []string
			if server.ShelvedImageID != "" {
				names = []string{eventImageInfo}
			}
			setEvents(record, rejection, append(names, eventScheduling)...)
			return nil
		}
		if err := s.volumes.NameDevices(serverID); err != nil {
			return err
		}
		// Nova connects the volumes before the step that would release the claim.
		if err := s.volumes.ConnectAttachments(s.compute.retainedVolumes(record)); err != nil {
			fault := connectionFault(err)
			s.compute.recordFault(record, fault)
			names := []string{eventScheduling, eventUnshelve}
			if server.ShelvedImageID != "" {
				names = append([]string{eventImageInfo}, names...)
			}
			setEvents(record, fault.Message, names...)
			record.claim = hostClaim{state: claimLeft}
			return nil
		}
		if s.networks.RebindDevicePorts(projectID, serverID, networkdomain.BindingHost) != nil {
			return s.failUnshelve(record)
		}
		if server.ShelvedImageID != "" {
			s.dropShelvedImage(request, server.ShelvedImageID)
			server.ShelvedImageID = ""
		}
		record.retained, record.claim, record.claimAborted = nil, hostClaim{}, false
		server.SetGuestState(domain.StatusActive)
		server.Placed = true
		server.AvailabilityZone = s.compute.hostZone()
		server.LaunchedAt = now
		return nil
	}, nil)
}

// startShelved starts a server that kept its host, without scheduling it or
// binding its ports. The failed offload left the ports unbound, and libvirt
// refuses such a port.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/manager.py#L1063-L1066
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/vif.py#L595-L638
func (s *Servers) startShelved(record *serverRecord, request ActionRequest) {
	server := &record.server
	unbound := slices.ContainsFunc(s.networks.DevicePorts(server.ProjectID, server.ID),
		func(port networkdomain.Port) bool { return port.Binding.VIFType() == networkdomain.VIFTypeUnbound })
	if unbound {
		const failure = "Unexpected vif_type=" + networkdomain.VIFTypeUnbound
		s.compute.recordFault(record, domain.Fault{
			Code: http.StatusInternalServerError, Message: failure, Exception: "InternalError",
		})
		setEvents(record, failure, eventStart)
		return
	}
	setEvents(record, "", eventStart)
	if server.ShelvedImageID != "" {
		s.dropShelvedImage(request, server.ShelvedImageID)
		server.ShelvedImageID = ""
	}
	record.guestGone = false
	server.SetGuestState(domain.StatusActive)
}

// failUnshelve leaves the server offloaded after Neutron refused to bind one of
// its ports. Nova has connected the volumes by then, so it reserves them again,
// and it keeps the ports that it bound before. It also saves the disk config that
// it clears for the spawn and restores only after one.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L7402-L7535
func (s *Servers) failUnshelve(record *serverRecord) error {
	const failure = "PortNotFoundClient"
	server := &record.server
	if err := s.volumes.ReplaceAttachments(server.ID, true); err != nil {
		return err
	}
	record.retained = record.attachments(s.volumes.ListAttachments(server.ID))
	record.claim = hostClaim{}
	server.AutoDiskConfig = false
	record.claimAborted = true
	s.compute.recordFault(record, domain.Fault{Code: 500, Message: failure})
	var names []string
	if server.ShelvedImageID != "" {
		names = []string{eventImageInfo}
	}
	setEvents(record, failure, append(names, eventScheduling, eventUnshelve)...)
	return nil
}

// retainedVolumes lists the volumes of an offloaded server under the attachments
// that its mappings name, even if Cinder has replaced them since.
func (s *Service) retainedVolumes(record *serverRecord) []volumedomain.Attachment {
	mapped := s.mappedVolumes(record)
	for i, attachment := range mapped {
		index := slices.IndexFunc(record.retained,
			func(kept volumedomain.Attachment) bool { return kept.VolumeID == attachment.VolumeID })
		if index >= 0 {
			mapped[i] = record.retained[index]
		}
	}
	return mapped
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4753-L4763
func checkUnshelveOffloaded(server domain.Server, destination ServerUnshelve) error {
	if (!destination.SetZone && destination.Host == "") || server.Status() == domain.StatusShelvedOffloaded {
		return nil
	}
	return &InvalidStateError{Message: fmt.Sprintf(
		`Specifying an availability zone or a host when unshelving server "%s" with status "%s" `+
			`is not supported. The server status must be SHELVED_OFFLOADED.`,
		server.ID, vmState(server.Status()))}
}

// checkUnshelveDestination returns the zone the server stays pinned to.
func (s *Servers) checkUnshelveDestination(server domain.Server, destination ServerUnshelve) (string, error) {
	zone := server.RequestedZone
	if destination.SetZone {
		if err := s.compute.checkAvailabilityZone(destination.Zone); err != nil {
			return "", err
		}
		zone = destination.Zone
	}
	if destination.Host == "" {
		return zone, nil
	}
	if !destination.AuthorizeHost() {
		return "", ErrUnshelveHostForbidden
	}
	if err := s.compute.checkRequestedDestination(destination.Host, ""); err != nil {
		return "", err
	}
	if (zone != "" || destination.EmptyZone) && zone != s.compute.hostZone() {
		return "", &UnshelveHostZoneError{Zone: zone}
	}
	return zone, nil
}
