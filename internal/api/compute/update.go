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

var errInvalidServerUpdate = errors.New("expected a server object containing only an optional valid name")

func (h handler) updateServer(w http.ResponseWriter, r *http.Request, scope requestScope) {
	data, ok := readRequestBody(w, r, "server update")
	if !ok {
		return
	}
	name, err := parseServerNameUpdate(data)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:servers:update")
	if !allowed {
		return
	}
	server, err := h.servers.UpdateName(scope.projectID, pathParam(r, "serverID"), name)
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to update the server.")
	default:
		writeJSON(w, http.StatusOK, struct {
			Server serverCore `json:"server"`
		}{Server: h.serverCore(r, server, scope.pathProject)})
	}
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
