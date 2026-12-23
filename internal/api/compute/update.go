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
	case errors.As(err, new(*appcompute.PinnedZoneError)):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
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
	envelope, err := validServerBody(data, updateServerSchema(version))
	if err != nil {
		return appcompute.ServerUpdate{}, err
	}
	var request struct {
		Name       *string `json:"name"`
		DiskConfig *string `json:"OS-DCF:diskConfig"`
		Hostname   *string `json:"hostname"`
	}
	fields, err := readUniqueObject(envelope["server"])
	if err != nil {
		return appcompute.ServerUpdate{}, err
	}
	if err := json.Unmarshal(envelope["server"], &request); err != nil {
		return appcompute.ServerUpdate{}, err
	}
	update := appcompute.ServerUpdate{Name: request.Name, Hostname: request.Hostname}
	if request.Name != nil {
		name := strings.TrimSpace(*request.Name)
		update.Name = &name
	}
	if request.DiskConfig != nil {
		automatic := *request.DiskConfig == "AUTO"
		update.AutoDiskConfig = &automatic
	}
	if fields["description"] != nil {
		update.SetDescription = true
		if err := json.Unmarshal(fields["description"], &update.Description); err != nil {
			return appcompute.ServerUpdate{}, err
		}
	}
	if fields["pinned_availability_zone"] != nil {
		update.SetPinnedZone = true
		if err := json.Unmarshal(fields["pinned_availability_zone"], &update.PinnedZone); err != nil {
			return appcompute.ServerUpdate{}, err
		}
	}
	if update.AccessIPv4, update.AccessIPv6, err = parseAccessIPs(fields); err != nil {
		return appcompute.ServerUpdate{}, err
	}
	return update, nil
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
