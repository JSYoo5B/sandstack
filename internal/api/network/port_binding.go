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
			return invalid(bindingVNICField,
				fmt.Sprintf("'%s' is not in %s", pythonText(raw), pythonStringList(vnicTypes)))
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
		profile := ""
		if !isNull(raw) {
			var object map[string]any
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.UseNumber()
			if decoder.Decode(&object) != nil || object == nil {
				return invalid(bindingProfileField, fmt.Sprintf("'%s' is not a dictionary", pythonText(raw)))
			}
			if len(object) > 0 {
				encoded, err := json.Marshal(object)
				if err != nil {
					return portBindingChanges{}, err
				}
				profile = string(encoded)
			}
		}
		var reason string
		switch {
		case strings.Contains(profile, "trusted"):
			reason = "Marking VIF as 'trusted' directly through the 'binding:profile' field of the port is not " +
				"allowed. Please enable the 'port_trusted_vif' ML2 plugin's extension and use the 'trusted' " +
				"field of the port instead"
		case len(profile) > maxBindingProfileLength:
			reason = "binding:profile value too large"
		}
		if reason != "" {
			return portBindingChanges{}, portBindingError{
				kind: "InvalidInput", message: "Invalid input for operation: " + reason + ".",
			}
		}
		changes.profile = &profile
	}
	return changes, nil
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
	PortFilter   bool   `json:"port_filter,omitempty"`
	Connectivity string `json:"connectivity,omitempty"`
}

type portBindingBody struct {
	VNICType   string           `json:"binding:vnic_type"`
	HostID     *string          `json:"binding:host_id,omitempty"`
	VIFType    *string          `json:"binding:vif_type,omitempty"`
	VIFDetails *vifDetails      `json:"binding:vif_details,omitempty"`
	Profile    *json.RawMessage `json:"binding:profile,omitempty"`
}

// describePortBinding reports the attributes the get_port rules let the caller
// read.
func (h handler) describePortBinding(caller policyCaller, port domain.Port) portBindingBody {
	body := portBindingBody{VNICType: port.Binding.VNIC()}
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
		body.VIFDetails = &vifDetails{}
		if vifType == domain.VIFTypeOVS && !port.Binding.Trunked {
			body.VIFDetails = &vifDetails{PortFilter: true, Connectivity: "l2"}
		}
	}
	if allowed("profile") {
		profile := json.RawMessage("{}")
		if port.Binding.Profile != "" {
			profile = json.RawMessage(port.Binding.Profile)
		}
		body.Profile = &profile
	}
	return body
}
