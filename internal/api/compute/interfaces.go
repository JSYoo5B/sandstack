package compute

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

type interfaceFixedIPBody struct {
	SubnetID  string `json:"subnet_id"`
	IPAddress string `json:"ip_address"`
}

type interfaceBody struct {
	PortState string                 `json:"port_state"`
	FixedIPs  []interfaceFixedIPBody `json:"fixed_ips"`
	PortID    string                 `json:"port_id"`
	NetID     string                 `json:"net_id"`
	MACAddr   string                 `json:"mac_addr"`
}

type interfaceResponse struct {
	Interface any `json:"interfaceAttachment"`
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/attach_interfaces.py#L34-L55
func describeVersionedInterface(attached appcompute.ServerInterface, version microversion) any {
	body := describeInterface(attached)
	if !version.atLeast(deviceTagViewVersion) {
		return body
	}
	return versionedView(body, []viewField{{key: "tag", value: attached.Tag}})
}

func describeInterface(attached appcompute.ServerInterface) interfaceBody {
	body := interfaceBody{
		PortState: attached.PortState,
		FixedIPs:  make([]interfaceFixedIPBody, len(attached.FixedIPs)),
		PortID:    attached.PortID,
		NetID:     attached.NetworkID,
		MACAddr:   attached.MACAddress,
	}
	for i, fixedIP := range attached.FixedIPs {
		body.FixedIPs[i] = interfaceFixedIPBody{SubnetID: fixedIP.SubnetID, IPAddress: fixedIP.Address.String()}
	}
	return body
}

func (h handler) listInterfaces(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-attach-interfaces:list")
	if !allowed {
		return
	}
	interfaces, err := h.servers.ListInterfaces(scope.projectID, pathParam(r, "serverID"))
	if err != nil {
		writeInterfaceError(w, r, err)
		return
	}
	response := struct {
		Interfaces []any `json:"interfaceAttachments"`
	}{Interfaces: make([]any, len(interfaces))}
	for i, attached := range interfaces {
		response.Interfaces[i] = describeVersionedInterface(attached, scope.version)
	}
	writeJSON(w, http.StatusOK, response)
}

func (h handler) showInterface(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-attach-interfaces:show")
	if !allowed {
		return
	}
	attached, err := h.servers.GetInterface(scope.projectID, pathParam(r, "serverID"), pathParam(r, "portID"))
	if err != nil {
		writeInterfaceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, interfaceResponse{Interface: describeVersionedInterface(attached, scope.version)})
}

func (h handler) attachInterface(w http.ResponseWriter, r *http.Request, scope requestScope) {
	data, ok := readRequestBody(w, r, "interface attachment")
	if !ok {
		return
	}
	spec, err := parseInterfaceAttach(data, scope.version)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}

	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-attach-interfaces:create")
	if !allowed {
		return
	}
	attached, err := h.servers.AttachInterface(scope.actionRequest(), pathParam(r, "serverID"), spec)
	if err != nil {
		writeInterfaceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, interfaceResponse{Interface: describeVersionedInterface(attached, scope.version)})
}

func (h handler) detachInterface(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-attach-interfaces:delete")
	if !allowed {
		return
	}
	err := h.servers.DetachInterface(scope.actionRequest(), pathParam(r, "serverID"), pathParam(r, "portID"))
	if err != nil {
		writeInterfaceError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeEmpty(w, http.StatusAccepted)
}

const portBindingFailedFault = "Unexpected API Error. Please report this at " +
	"http://bugs.launchpad.net/nova/ and attach the Nova API log if possible.\n" +
	"<class 'nova.exception.PortBindingFailed_Remote'>"

func writeInterfaceError(w http.ResponseWriter, r *http.Request, err error) {
	var stateErr *appcompute.InvalidStateError
	var lockedErr *appcompute.LockedError
	var interfaceErr *appcompute.InterfaceError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.As(err, &lockedErr), errors.As(err, &stateErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.Is(err, appcompute.ErrPortBindingFailed):
		writeFault(w, http.StatusInternalServerError, "computeFault", portBindingFailedFault)
	case !errors.As(err, &interfaceErr):
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to change the server's interfaces.")
	case errors.Is(err, appcompute.ErrPortNotFound), errors.Is(err, appcompute.ErrNetworkNotFound),
		errors.Is(err, appcompute.ErrInterfaceNotAttached):
		writeFault(w, http.StatusNotFound, "itemNotFound", interfaceErr.Message)
	case errors.Is(err, appcompute.ErrPortInUse), errors.Is(err, appcompute.ErrFixedIPInUse):
		writeFault(w, http.StatusConflict, "conflictingRequest", interfaceErr.Message)
	case errors.Is(err, appcompute.ErrExternalNetworkAttach):
		writeFault(w, http.StatusForbidden, "forbidden", interfaceErr.Message)
	default:
		writeFault(w, http.StatusBadRequest, "badRequest", interfaceErr.Message)
	}
}

func parseInterfaceAttach(data []byte, version microversion) (appcompute.InterfaceAttach, error) {
	envelope, err := readUniqueObject(data)
	if err != nil {
		return appcompute.InterfaceAttach{}, errors.New("Invalid input for interface attachment: expected an object.")
	}
	for key := range envelope {
		if key != "interfaceAttachment" {
			return appcompute.InterfaceAttach{}, additionalPropertyError(key)
		}
	}
	raw, ok := envelope["interfaceAttachment"]
	if !ok {
		return appcompute.InterfaceAttach{}, nil
	}
	fields, err := readUniqueObject(raw)
	if err != nil {
		return appcompute.InterfaceAttach{}, errors.New("Invalid input for field 'interfaceAttachment'.")
	}
	var spec appcompute.InterfaceAttach
	for key, value := range fields {
		switch key {
		case "net_id":
			spec.NetworkID, err = parseInterfaceUUID(key, value)
		case "port_id":
			spec.PortID, err = parseInterfaceUUID(key, value)
		case "fixed_ips":
			spec.FixedIP, err = parseInterfaceFixedIPs(value)
		case "tag":
			spec.Tag, err = parseInterfaceTag(value, version)
		default:
			err = additionalPropertyError(key)
		}
		if err != nil {
			return appcompute.InterfaceAttach{}, err
		}
	}
	return spec, nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/attach_interfaces.py#L49-L50
func parseInterfaceTag(value json.RawMessage, version microversion) (*string, error) {
	if !version.atLeast(49) {
		return nil, additionalPropertyError("tag")
	}
	var tag *string
	if json.Unmarshal(value, &tag) != nil || tag == nil || !domaincompute.ValidTag(*tag) {
		return nil, errors.New("Invalid input for field 'tag'.")
	}
	return tag, nil
}

func additionalPropertyError(key string) error {
	return errors.New("Additional properties are not allowed ('" + key + "' was unexpected).")
}

func parseInterfaceUUID(key string, value json.RawMessage) (string, error) {
	var id string
	if json.Unmarshal(value, &id) != nil || value[0] != '"' || !isUUIDLike(id) {
		return "", errors.New("Invalid input for field '" + key + "'.")
	}
	return id, nil
}

func parseInterfaceFixedIPs(value json.RawMessage) (*netip.Addr, error) {
	invalid := errors.New("Invalid input for field 'fixed_ips'.")
	var items []json.RawMessage
	if json.Unmarshal(value, &items) != nil || value[0] != '[' || len(items) != 1 {
		return nil, invalid
	}
	fields, err := readUniqueObject(items[0])
	if err != nil || len(fields) != 1 {
		return nil, invalid
	}
	raw, ok := fields["ip_address"]
	if !ok {
		return nil, invalid
	}
	var text string
	if json.Unmarshal(raw, &text) != nil || raw[0] != '"' {
		return nil, invalid
	}
	address, err := netip.ParseAddr(text)
	if err != nil || address.Zone() != "" {
		return nil, invalid
	}
	return &address, nil
}
