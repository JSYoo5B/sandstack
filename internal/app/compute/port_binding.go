package compute

import networkdomain "github.com/JSYoo5B/sandstack/internal/domain/network"

const networkAllocationFailure = "Failed to allocate the network(s), not rescheduling."

// bindServerPort binds a requested port to the server. As Nova does, it leaves
// a port whose binding already failed untouched, while a port that fails on
// this binding stays bound.
func (s *Servers) bindServerPort(projectID, portID, serverID string) (networkdomain.Port, bool, error) {
	current, err := s.networks.GetPort(projectID, portID)
	if err == nil && bindingFailed(current) {
		return networkdomain.Port{}, true, nil
	}
	port, err := s.networks.BindPort(projectID, portID, serverID, networkdomain.DeviceOwnerCompute)
	if err != nil {
		return networkdomain.Port{}, false, err
	}
	return port, bindingFailed(port), nil
}

func bindingFailed(port networkdomain.Port) bool {
	return port.Binding.VIFType() == networkdomain.VIFTypeBindingFailed
}
