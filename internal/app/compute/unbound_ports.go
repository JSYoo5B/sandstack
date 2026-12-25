package compute

import (
	"net/http"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	networkdomain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type devicePortLookup interface {
	DevicePorts(projectID, deviceID string) []networkdomain.Port
}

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
		Code: http.StatusInternalServerError, Message: "Unexpected vif_type=" + networkdomain.VIFTypeUnbound,
		Exception: "InternalError",
	})
	return true
}

func (s *Service) hasUnboundPort(server domain.Server) bool {
	return s.ports != nil && slices.ContainsFunc(s.ports.DevicePorts(server.ProjectID, server.ID),
		func(port networkdomain.Port) bool { return port.Binding.VIFType() == networkdomain.VIFTypeUnbound })
}
