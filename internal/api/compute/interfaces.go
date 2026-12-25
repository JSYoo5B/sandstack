package compute

import (
	"errors"
	"net/http"
	"net/netip"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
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
	body, ok := readNovaBody(w, r, "interface attachment")
	if !ok || !validateNovaBody(w, body, attachInterfaceSchema(scope.version)) {
		return
	}
	spec := interfaceAttachOf(body)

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

func writeInterfaceError(w http.ResponseWriter, r *http.Request, err error) {
	action := "attach_interface"
	if r.Method == http.MethodDelete {
		action = "detach_interface"
	}
	var stateErr *appcompute.InvalidStateError
	var lockedErr *appcompute.LockedError
	var interfaceErr *appcompute.InterfaceError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.As(err, new(*appcompute.UnqualifiedStateError)):
		writeFault(w, http.StatusConflict, "conflictingRequest", invalidStateFault(pathParam(r, "serverID"), action))
	case errors.As(err, &lockedErr), errors.As(err, &stateErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.Is(err, appcompute.ErrPortBindingFailed):
		writeUnexpectedFault(w, "nova.exception_Remote.PortBindingFailed_Remote")
	case errors.Is(err, appcompute.ErrInterfaceNetworkUnknown):
		writeUnexpectedFault(w, "oslo_messaging.rpc.client.RemoteError")
	case errors.Is(err, appcompute.ErrInterfaceFixedIPInvalid):
		writeUnexpectedFault(w, "nova.exception_Remote.InvalidInput_Remote")
	case errors.Is(err, appcompute.ErrPortLimitExceeded):
		writeFault(w, http.StatusForbidden, "forbidden", "Maximum number of ports exceeded")
	case !errors.As(err, &interfaceErr):
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to change the server's interfaces.")
	case errors.Is(err, appcompute.ErrInterfaceAttachFailed):
		writeFault(w, http.StatusInternalServerError, "computeFault", interfaceErr.Message)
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

func interfaceAttachOf(body pyValue) appcompute.InterfaceAttach {
	attachment := body.fields["interfaceAttachment"]
	spec := appcompute.InterfaceAttach{
		NetworkID: attachment.fields["net_id"].text,
		PortID:    attachment.fields["port_id"].text,
	}
	if value, ok := attachment.field("fixed_ips"); ok {
		address := netip.MustParseAddr(value.items[0].fields["ip_address"].text)
		spec.FixedIP = &address
	}
	if value, ok := attachment.field("tag"); ok {
		spec.Tag = &value.text
	}
	return spec
}
