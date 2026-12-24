package network

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const (
	bindingHostField    = "binding:host_id"
	bindingVNICField    = "binding:vnic_type"
	bindingProfileField = "binding:profile"

	maxBindingProfileLength = 4095
)

var vnicTypes = []string{
	"normal", "direct", "macvtap", "baremetal", "direct-physical", "virtio-forwarder", "smart-nic",
	"vdpa", "accelerator-direct", "accelerator-direct-physical", "remote-managed",
}

type portBindingError struct{ kind, message string }

func (e portBindingError) Error() string { return e.message }

type portBindingChanges struct {
	host    *string
	vnic    *string
	profile *string
}

func parsePortBinding(fields map[string]json.RawMessage) (portBindingChanges, error) {
	var changes portBindingChanges
	invalid := func(attribute, reason string) (portBindingChanges, error) {
		return portBindingChanges{}, portBindingError{
			kind: "HTTPBadRequest", message: "Invalid input for " + attribute + ". Reason: " + reason + ".",
		}
	}
	if raw, found := fields[bindingVNICField]; found {
		var vnic string
		if !decodeCreateField(raw, &vnic) || !slices.Contains(vnicTypes, vnic) {
			return invalid(bindingVNICField, pythonText(raw)+" is not in valid_values")
		}
		changes.vnic = &vnic
	}
	if raw, found := fields[bindingHostField]; found {
		var host string
		if !isNull(raw) {
			host = pythonText(raw)
		}
		changes.host = &host
	}
	if raw, found := fields[bindingProfileField]; found {
		profile, reason := parseBindingProfile(raw)
		if reason != "" {
			return invalid(bindingProfileField, reason)
		}
		if err := checkBindingProfile(profile); err != nil {
			return portBindingChanges{}, err
		}
		changes.profile = &profile
	}
	return changes, nil
}

func parseBindingProfile(raw json.RawMessage) (string, string) {
	if isNull(raw) {
		return "", ""
	}
	var object map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&object) != nil || object == nil {
		return "", fmt.Sprintf("'%s' is not a dictionary", pythonText(raw))
	}
	if len(object) == 0 {
		return "", ""
	}
	encoded, err := json.Marshal(object)
	if err != nil {
		return "", err.Error()
	}
	return string(encoded), ""
}

func checkBindingProfile(profile string) error {
	var reason string
	switch {
	case strings.Contains(profile, "trusted"):
		reason = "Marking VIF as 'trusted' directly through the 'binding:profile' field of the port is not " +
			"allowed. Please enable the 'port_trusted_vif' ML2 plugin's extension and use the 'trusted' " +
			"field of the port instead"
	case len(profile) > maxBindingProfileLength:
		reason = "binding:profile value too large"
	default:
		return nil
	}
	return portBindingError{kind: "InvalidInput", message: "Invalid input for operation: " + reason + "."}
}

func (c portBindingChanges) binding() domain.PortBinding {
	var binding domain.PortBinding
	if c.host != nil {
		binding.Host = *c.host
	}
	if c.vnic != nil {
		binding.VNICType = *c.vnic
	}
	if c.profile != nil {
		binding.Profile = *c.profile
	}
	return binding
}

func portBindingPolicyAttributes(fields map[string]json.RawMessage) []app.PolicyAttribute {
	var attributes []app.PolicyAttribute
	for _, name := range []string{bindingHostField, bindingProfileField, bindingVNICField} {
		if _, present := fields[name]; present {
			attributes = append(attributes, app.PolicyAttribute{Name: name})
		}
	}
	return attributes
}

type vifDetails struct {
	PortFilter   bool              `json:"port_filter,omitempty"`
	Connectivity string            `json:"connectivity,omitempty"`
	OVSCreateTap bool              `json:"ovs_create_tap,omitempty"`
	BridgeName   string            `json:"bridge_name,omitempty"`
	DatapathType string            `json:"datapath_type,omitempty"`
	BoundDrivers map[string]string `json:"bound_drivers,omitempty"`
}

type portBindingBody struct {
	VNICType   *string          `json:"binding:vnic_type,omitempty"`
	HostID     *string          `json:"binding:host_id,omitempty"`
	VIFType    *string          `json:"binding:vif_type,omitempty"`
	VIFDetails *vifDetails      `json:"binding:vif_details,omitempty"`
	Profile    *json.RawMessage `json:"binding:profile,omitempty"`
}

// describePortBinding reports the attributes the get_port rules let the caller
// read.
func (h handler) describePortBinding(caller policyCaller, port domain.Port) portBindingBody {
	if port.ActiveBindingDeleted {
		return portBindingBody{}
	}
	vnicType := port.Binding.VNIC()
	body := portBindingBody{VNICType: &vnicType}
	target, _ := h.service.PortTarget(port.ID)
	allowed := func(attribute string) bool { return caller.allowed("get_port:binding:"+attribute, target) }
	if allowed("host_id") {
		body.HostID = &port.Binding.Host
	}
	vifType := port.Binding.VIFType()
	if allowed("vif_type") {
		body.VIFType = &vifType
	}
	if allowed("vif_details") {
		body.VIFDetails = describePortVIFDetails(port.Binding)
	}
	if allowed("profile") {
		profile := describeBindingProfile(port.Binding)
		body.Profile = &profile
	}
	return body
}

// describeVIFDetails reports what the OVN driver stores when it binds a port.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/mech_driver.py#L238-L260
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/mech_driver.py#L1474-L1492
func describeVIFDetails(binding domain.PortBinding) *vifDetails {
	if binding.VIFType() != domain.VIFTypeOVS || binding.Trunked {
		return &vifDetails{}
	}
	return &vifDetails{
		PortFilter: true, Connectivity: "l2", OVSCreateTap: true, BridgeName: "br-int", DatapathType: "system",
	}
}

// describePortVIFDetails adds the driver of each binding level, which Neutron
// reports on the port and not on its bindings.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L964-L968
func describePortVIFDetails(binding domain.PortBinding) *vifDetails {
	details := describeVIFDetails(binding)
	if details.BridgeName != "" {
		details.BoundDrivers = map[string]string{"0": "ovn"}
	}
	return details
}

func describeBindingProfile(binding domain.PortBinding) json.RawMessage {
	if binding.Profile == "" {
		return json.RawMessage("{}")
	}
	return json.RawMessage(binding.Profile)
}
