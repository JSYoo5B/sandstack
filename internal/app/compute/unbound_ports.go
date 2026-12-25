package compute

import (
	"net/http"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	networkdomain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type devicePortLookup interface {
	DevicePorts(projectID, deviceID string) []networkdomain.Port
}

const unexpectedUnboundVIF = "Unexpected vif_type=" + networkdomain.VIFTypeUnbound

// failUnboundPowerOn fails an action that creates the guest of a placed server
// again without binding its ports first. A refused offload leaves the ports
// unbound, and libvirt refuses such a port.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L4402-L4409
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/vif.py#L595-L638
func (s *Service) failUnboundPowerOn(record *serverRecord, request ActionRequest, action string) bool {
	if !record.server.Placed || !s.hasUnboundPort(record.server) {
		return false
	}
	s.failAction(record, request, action, domain.Fault{
		Code: http.StatusInternalServerError, Message: unexpectedUnboundVIF,
		Exception: "InternalError",
	})
	return true
}

// hasUnboundPort looks at the ports in Nova's cache. A port that only names the
// server as its device is not among them: Nova does not refresh the cache from
// Neutron by itself, and Neutron reports changes of compute ports only.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L2071-L2075
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conf/compute.py#L1132-L1133
func (s *Service) hasUnboundPort(server domain.Server) bool {
	return s.ports != nil && slices.ContainsFunc(s.ports.DevicePorts(server.ProjectID, server.ID),
		func(port networkdomain.Port) bool {
			attached := slices.ContainsFunc(server.Ports,
				func(known domain.ServerPort) bool { return known.ID == port.ID })
			return (attached || strings.HasPrefix(port.DeviceOwner, "compute:")) &&
				port.Binding.VIFType() == networkdomain.VIFTypeUnbound
		})
}

// unboundRescue is the fault of a rescue, which also creates the guest again.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4919-L4933
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L2521-L2536
func unboundRescue(serverID string) domain.Fault {
	return domain.Fault{
		Code:    http.StatusBadRequest,
		Message: "Instance " + serverID + " cannot be rescued: Driver Error: " + unexpectedUnboundVIF,
	}
}
