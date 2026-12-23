package network

import (
	"bytes"
	"encoding/json"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/ovn_client.py#L3369-L3370
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/trunk/drivers/ovn/trunk_driver.py
func (s *Service) trunkHandled(parentID string) bool {
	return !slices.Contains([]string{"direct", "direct-physical", "macvtap", "baremetal"},
		s.ports[parentID].Binding.VNIC())
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/trunk/plugin.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/trunk/drivers/ovn/trunk_driver.py
func (s *Service) replugTrunk(before domain.Port) {
	id, found := s.parentPortTrunk(before.ID)
	if !found {
		return
	}
	parent := s.ports[before.ID]
	trunk := s.trunks[id]
	status := trunk.Status
	if parent.Binding.VIFType() == domain.VIFTypeUnbound && before.Binding.VIFType() != domain.VIFTypeUnbound {
		status = domain.TrunkStatusDown
	}
	if parent.Status() == "ACTIVE" && before.Status() != "ACTIVE" {
		status = domain.TrunkStatusActive
	}
	for _, subPort := range trunk.SubPorts {
		port := s.ports[subPort.PortID]
		if port.DeviceOwner == domain.DeviceOwnerSubPort {
			port.TrunkWired = parent.Plugged()
			s.ports[port.ID] = port
		}
	}
	if status != trunk.Status {
		trunk.Status = status
		s.revise(&trunk.StandardAttributes)
		s.trunks[id] = trunk
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/trunk/drivers/ovn/trunk_driver.py
func (s *Service) setSubPorts(parentID string, subPorts []domain.SubPort) {
	plugged := s.ports[parentID].Plugged()
	for _, subPort := range subPorts {
		port := s.ports[subPort.PortID]
		port.DeviceOwner = domain.DeviceOwnerSubPort
		port.Binding.Trunked = true
		port.Binding.Profile = editProfile(port.Binding.Profile, func(profile map[string]any) {
			profile["parent_name"] = parentID
			profile["tag"] = subPort.SegmentationID
		})
		port.TrunkWired = plugged
		s.revise(&port.StandardAttributes)
		s.ports[port.ID] = port
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/trunk/drivers/ovn/trunk_driver.py
func (s *Service) unsetSubPorts(portIDs []string) {
	for _, portID := range portIDs {
		port := s.ports[portID]
		port.DeviceOwner = ""
		port.Binding.Trunked = false
		port.Binding.Profile = editProfile(port.Binding.Profile, func(profile map[string]any) {
			delete(profile, "parent_name")
			delete(profile, "tag")
		})
		port.TrunkWired = false
		s.revise(&port.StandardAttributes)
		s.ports[port.ID] = port
	}
}

func editProfile(text string, edit func(map[string]any)) string {
	profile := map[string]any{}
	if text != "" {
		decoder := json.NewDecoder(bytes.NewReader([]byte(text)))
		decoder.UseNumber()
		if err := decoder.Decode(&profile); err != nil {
			return text
		}
	}
	edit(profile)
	if len(profile) == 0 {
		return ""
	}
	encoded, err := json.Marshal(profile)
	if err != nil {
		return text
	}
	return string(encoded)
}
