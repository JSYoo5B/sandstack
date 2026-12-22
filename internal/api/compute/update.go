package compute

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

const (
	hostnameMicroversion     = 90
	fqdnHostnameMicroversion = 94
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L261-L266
var hostnameSchema = schema{
	typeRule("string"),
	patternRule(anchoredPattern("^[a-zA-Z0-9]+[a-zA-Z0-9-]*[a-zA-Z0-9]+$", `^[a-zA-Z0-9]+[a-zA-Z0-9-]*[a-zA-Z0-9]+$`)),
	minLengthRule(2),
	maxLengthRule(63),
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L268-L279
var fqdnHostnameSchema = schema{
	typeRule("string"),
	patternRule(anchoredPattern("^[a-zA-Z0-9-._]*$", `^[a-zA-Z0-9._-]*$`)),
	minLengthRule(1),
	maxLengthRule(255),
}

// parseHostname returns "" for an absent hostname.
func parseHostname(raw json.RawMessage, version microversion) (string, error) {
	if raw == nil {
		return "", nil
	}
	value, err := decodePython(raw)
	if err != nil {
		return "", err
	}
	accepted := hostnameSchema
	if version.atLeast(fqdnHostnameMicroversion) {
		accepted = fqdnHostnameSchema
	}
	if err := accepted.check(value, []string{"hostname"}); err != nil {
		return "", err
	}
	return value.text, nil
}

var (
	errInvalidServerUpdate            = errors.New("expected a server object containing only an optional valid name")
	errInvalidServerDescriptionUpdate = errors.New(
		"expected a server object containing only an optional valid name and description")
)

func (h handler) updateServer(w http.ResponseWriter, r *http.Request, scope requestScope) {
	data, ok := readRequestBody(w, r, "server update")
	if !ok {
		return
	}
	update, err := parseServerUpdate(data, scope.version)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:servers:update")
	if !allowed {
		return
	}
	server, err := h.servers.Update(scope.projectID, pathParam(r, "serverID"), update)
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to update the server.")
	default:
		if scope.version.atLeast(apiCleanupVersion) {
			view := h.fullView(scope, server.ProjectID)
			writeJSON(w, http.StatusOK, serverResponse{Server: h.detailedServer(r, server, scope.pathProject, view)})
			return
		}
		view := h.memberView(scope, server.ProjectID)
		writeJSON(w, http.StatusOK, serverResponse{
			Server: versionedView(h.serverCore(r, server, scope.pathProject, view), mutationFields(server, view)),
		})
	}
}

func parseServerUpdate(data []byte, version microversion) (appcompute.ServerUpdate, error) {
	if !version.atLeast(19) {
		name, err := parseServerNameUpdate(data)
		return appcompute.ServerUpdate{Name: name}, err
	}
	envelope, err := readUniqueObject(data)
	if err != nil || !utf8.Valid(data) || len(envelope) != 1 {
		return appcompute.ServerUpdate{}, errInvalidServerDescriptionUpdate
	}
	fields, err := readUniqueObject(envelope["server"])
	if err != nil {
		return appcompute.ServerUpdate{}, errInvalidServerDescriptionUpdate
	}
	var update appcompute.ServerUpdate
	for key, value := range fields {
		switch key {
		case "name":
			var name string
			if json.Unmarshal(value, &name) != nil || !validServerName(name) {
				return appcompute.ServerUpdate{}, errInvalidServerDescriptionUpdate
			}
			update.Name = &name
		case "description":
			description, valid := parseDescription(value)
			if !valid {
				return appcompute.ServerUpdate{}, errInvalidServerDescriptionUpdate
			}
			update.SetDescription, update.Description = true, description
		case "hostname":
			if !version.atLeast(hostnameMicroversion) {
				return appcompute.ServerUpdate{}, errInvalidServerDescriptionUpdate
			}
			hostname, err := parseHostname(value, version)
			if err != nil {
				return appcompute.ServerUpdate{}, err
			}
			update.Hostname = &hostname
		default:
			return appcompute.ServerUpdate{}, errInvalidServerDescriptionUpdate
		}
	}
	return update, nil
}

func parseServerNameUpdate(data []byte) (*string, error) {
	envelope, err := readUniqueObject(data)
	if err != nil || !utf8.Valid(data) || len(envelope) != 1 {
		return nil, errInvalidServerUpdate
	}
	fields, err := readUniqueObject(envelope["server"])
	if err != nil {
		return nil, errInvalidServerUpdate
	}
	if len(fields) == 0 {
		return nil, nil
	}
	var name string
	if len(fields) != 1 || json.Unmarshal(fields["name"], &name) != nil || !validServerName(name) {
		return nil, errInvalidServerUpdate
	}
	return &name, nil
}

func validServerName(name string) bool {
	if name == "" || utf8.RuneCountInString(name) > 255 || strings.TrimSpace(name) != name {
		return false
	}
	// Nova builds its printable name character ranges from code points below U+FFFF.
	for _, char := range name {
		if char >= 0xFFFF || !unicode.IsGraphic(char) {
			return false
		}
	}
	return true
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L336-L341
func parseDescription(value json.RawMessage) (*string, bool) {
	if string(value) == "null" {
		return nil, true
	}
	text, ok := jsonString(value)
	if !ok || utf8.RuneCountInString(text) > 255 {
		return nil, false
	}
	for _, char := range text {
		if char >= 0xFFFF || !unicode.IsGraphic(char) {
			return nil, false
		}
	}
	return &text, true
}
