package network

import (
	"errors"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrPortMACUpdateForbidden = errors.New("port MAC update is forbidden")
var ErrUnsupportedPortDeviceOwner = errors.New("port device owner does not support MAC changes")
var ErrPortMACAddressGeneration = errors.New("port MAC address generation failed")

type PortMACUpdateAccess struct {
	Manager bool
	Admin   bool
	Service bool
}

type UnsupportedPortDeviceOwnerError struct {
	PortID      string
	DeviceOwner string
}

func (e *UnsupportedPortDeviceOwnerError) Error() string {
	return ErrUnsupportedPortDeviceOwner.Error()
}
func (e *UnsupportedPortDeviceOwnerError) Unwrap() error { return ErrUnsupportedPortDeviceOwner }

type PortMACAddressGenerationError struct{ NetworkID string }

func (e *PortMACAddressGenerationError) Error() string { return ErrPortMACAddressGeneration.Error() }
func (e *PortMACAddressGenerationError) Unwrap() error { return ErrPortMACAddressGeneration }

type PortBoundError struct {
	PortID  string
	VIFType string
	OldMAC  string
	NewMAC  string
}

func (e *PortBoundError) Error() string {
	return "Unable to complete operation on port " + e.PortID + ", port is already bound, port type: " +
		e.VIFType + ", old_mac " + e.OldMAC + ", new_mac " + e.NewMAC + "."
}

// checkBoundPortMAC refuses a new MAC for a port plugged into a host. Ports of
// network services have no host under the OVN driver.
//
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/plugin.py#L485-L495
func (s *Service) checkBoundPortMAC(port domain.Port, requested *string) error {
	vifType := port.Binding.VIFType()
	if requested == nil || *requested == port.MACAddress || strings.HasPrefix(port.DeviceOwner, "network:") ||
		vifType == domain.VIFTypeUnbound || vifType == domain.VIFTypeBindingFailed {
		return nil
	}
	mac := *requested
	if mac == "" {
		generated, err := s.regeneratedPortMACAddress(port)
		if err != nil {
			return err
		}
		mac = generated
	}
	return &PortBoundError{PortID: port.ID, VIFType: vifType, OldMAC: port.MACAddress, NewMAC: mac}
}

func (s *Service) checkPortMACUpdateAccess(
	port domain.Port, requested *string, access PortMACUpdateAccess,
) error {
	if requested == nil {
		return nil
	}
	if !access.Admin && !access.Service &&
		(!access.Manager || s.networks[port.NetworkID].ProjectID != port.ProjectID) {
		return ErrPortMACUpdateForbidden
	}
	if *requested != port.MACAddress && strings.HasPrefix(port.DeviceOwner, "network:") {
		return &UnsupportedPortDeviceOwnerError{PortID: port.ID, DeviceOwner: port.DeviceOwner}
	}
	return nil
}

func (s *Service) updatedPortMACAddress(port domain.Port, requested string) (string, error) {
	if requested == port.MACAddress {
		return requested, nil
	}
	if requested == "" {
		return s.regeneratedPortMACAddress(port)
	}
	for _, other := range s.ports {
		if other.ID != port.ID && other.NetworkID == port.NetworkID && other.MACAddress == requested {
			return "", &PortMACAddressInUseError{MACAddress: requested, NetworkID: port.NetworkID}
		}
	}
	return requested, nil
}

// A generated seed is used only for its MAC, not as a new resource ID. Existing
// resource IDs and MACs on other networks must not constrain this search.
func (s *Service) regeneratedPortMACAddress(port domain.Port) (string, error) {
	failure := &PortMACAddressGenerationError{NetworkID: port.NetworkID}
	if s.newID == nil {
		return "", failure
	}
	for range networkIDAttempts {
		seed := s.newID()
		if !networkIDPattern.MatchString(seed) {
			return "", failure
		}
		mac := portMAC(seed)
		if mac == port.MACAddress {
			continue
		}
		used := false
		for _, other := range s.ports {
			if other.ID != port.ID && other.NetworkID == port.NetworkID && other.MACAddress == mac {
				used = true
				break
			}
		}
		if !used {
			return mac, nil
		}
	}
	return "", failure
}
