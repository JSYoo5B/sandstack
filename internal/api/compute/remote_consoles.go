package compute

import (
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

const (
	remoteConsolesRule    = "os_compute_api:os-remote-consoles"
	consoleAuthTokensRule = "os_compute_api:os-console-auth-tokens"

	remoteConsoleVersion    = 6
	webMKSConsoleVersion    = 8
	consoleAuthTokenVersion = 31
	spiceDirectVersion      = 99

	rdpConsoleAction = "os-getRDPConsole"
	vncConsoleAction = "os-getVNCConsole"

	resourceNotFoundFault  = "The resource could not be found."
	malformedRequestFault  = "The server could not comply with the request since it is either malformed or otherwise incorrect."
	invalidConsoleTypeText = "Unexpected API Error. Please report this at http://bugs.launchpad.net/nova/ " +
		"and attach the Nova API log if possible.\n<class 'nova.exception.ConsoleTypeInvalid'>"
)

var consoleActions = []struct {
	name, protocol string
	types          []string
}{
	{vncConsoleAction, "vnc", []string{"novnc", "xvpvnc"}},
	{"os-getSPICEConsole", "spice", []string{"spice-html5"}},
	{rdpConsoleAction, "rdp", nil},
	{"os-getSerialConsole", "serial", []string{"serial"}},
}

type remoteConsole struct {
	Protocol string `json:"protocol,omitempty"`
	Type     string `json:"type"`
	URL      string `json:"url"`
}

func stringEnum(values ...string) schema {
	choices := make([]pyValue, len(values))
	for i, value := range values {
		choices[i] = pyValue{kind: pyString, text: value}
	}
	return schema{typeRule("string"), enumRule(choices...)}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/remote_consoles.py#L82-L121
func remoteConsoleSchema(version microversion) schema {
	protocols := []string{"vnc", "spice", "serial", "rdp"}
	types := []string{"novnc", "xvpvnc", "spice-html5", "serial", "rdp-html5"}
	if version.atLeast(webMKSConsoleVersion) {
		protocols = append(protocols, "mks")
		types = append(types, "webmks")
	}
	if version.atLeast(spiceDirectVersion) {
		types = append(types, "spice-direct")
	}
	return envelopeSchema("remote_console", schema{
		typeRule("object"),
		propertiesRule(
			property{"protocol", stringEnum(protocols...)},
			property{"type", stringEnum(types...)},
		),
		requiredRule("protocol", "type"),
		closedRule("protocol", "type"),
	})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/remote_consoles.py#L160-L209
func (h handler) createRemoteConsole(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !scope.version.atLeast(remoteConsoleVersion) {
		writeFault(w, http.StatusNotFound, "itemNotFound", resourceNotFoundFault)
		return
	}
	body, ok := readNovaBody(w, r, "remote console")
	if !ok || !validateNovaBody(w, body, remoteConsoleSchema(scope.version)) {
		return
	}
	scope, allowed := h.authorizeServer(w, r, scope, remoteConsolesRule)
	if !allowed {
		return
	}
	fields := body.fields["remote_console"].fields
	console := remoteConsole{Protocol: fields["protocol"].text, Type: fields["type"].text}
	url, err := h.service.RemoteConsole(scope.projectID, pathParam(r, "serverID"), console.Protocol, console.Type)
	if err != nil {
		var invalid *appcompute.ConsoleTypeError
		if errors.As(err, &invalid) {
			writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
			return
		}
		writeConsoleError(w, r, err)
		return
	}
	console.URL = url
	writeJSON(w, http.StatusOK, struct {
		RemoteConsole remoteConsole `json:"remote_console"`
	}{console})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/remote_consoles.py#L45-L158
func (h handler) getServerConsole(
	w http.ResponseWriter, r *http.Request, scope requestScope, name, protocol string, types []string, data []byte,
) {
	if scope.version.atLeast(remoteConsoleVersion) {
		writeFault(w, http.StatusNotFound, "itemNotFound", resourceNotFoundFault)
		return
	}
	if name == rdpConsoleAction {
		writeFault(w, http.StatusBadRequest, "badRequest", malformedRequestFault)
		return
	}
	body, err := decodePython(data)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	rules := envelopeSchema(name, schema{
		typeRule("object"),
		propertiesRule(property{"type", stringEnum(types...)}),
		requiredRule("type"),
		closedRule("type"),
	})
	if !validateNovaBody(w, body, rules) || !h.authorizeProject(w, scope, remoteConsolesRule) {
		return
	}
	serverID := pathParam(r, "serverID")
	if owner, found := h.service.Owner(serverID); found && scope.admin {
		scope = scope.onProject(owner.ProjectID)
	}
	consoleType := body.fields[name].fields["type"].text
	url, err := h.service.RemoteConsole(scope.projectID, serverID, protocol, consoleType)
	if errors.Is(err, appcompute.ErrConsoleWhileDeleting) && name == vncConsoleAction {
		writeFault(w, http.StatusConflict, "conflictingRequest",
			"Cannot 'get_vnc_console' instance "+serverID+" while it is in task_state deleting")
		return
	}
	if err != nil {
		writeConsoleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Console remoteConsole `json:"console"`
	}{remoteConsole{Type: consoleType, URL: url}})
}

func writeConsoleError(w http.ResponseWriter, r *http.Request, err error) {
	var notReady *appcompute.NotReadyError
	var unavailable *appcompute.ConsoleUnavailableError
	var invalid *appcompute.ConsoleTypeError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.As(err, &notReady):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.As(err, &unavailable):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.Is(err, appcompute.ErrConsoleWhileDeleting):
		writeUnexpectedFault(w, "nova.exception.InstanceInvalidState")
	case errors.As(err, &invalid):
		writeFault(w, http.StatusInternalServerError, "computeFault", invalidConsoleTypeText)
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to open a console.")
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/console_auth_tokens.py#L33-L109
func (h handler) showConsoleAuthToken(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if scope.version.atLeast(spiceDirectVersion) {
		if fault := unexpectedQueryFault(r.URL.RawQuery, nil); fault != "" {
			writeFault(w, http.StatusBadRequest, "badRequest", fault)
			return
		}
	}
	if !scope.version.atLeast(consoleAuthTokenVersion) {
		writeFault(w, http.StatusBadRequest, "badRequest", malformedRequestFault)
		return
	}
	if !h.authorizeProject(w, scope, consoleAuthTokensRule) {
		return
	}
	connection, found := h.service.ConsoleConnection(pathParam(r, "consoleToken"))
	if !found {
		writeFault(w, http.StatusNotFound, "itemNotFound", "Token not found")
		return
	}
	type console struct {
		InstanceID         string `json:"instance_uuid"`
		Host               string `json:"host"`
		Port               int    `json:"port"`
		InternalAccessPath string `json:"internal_access_path"`
	}
	writeJSON(w, http.StatusOK, struct {
		Console console `json:"console"`
	}{console{connection.InstanceID, connection.Host, connection.Port, connection.InternalAccessPath}})
}
