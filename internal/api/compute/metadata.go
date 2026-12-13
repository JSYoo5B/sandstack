package compute

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"unicode/utf8"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

var metadataKey = regexp.MustCompile(`^[a-zA-Z0-9_.: -]{1,255}$`)
var errInvalidMetadata = errors.New("expected a metadata object with valid keys and string values")

type metadataResponse struct {
	Metadata map[string]string `json:"metadata"`
}

func (h handler) showServerMetadata(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:server-metadata:index")
	if !allowed {
		return
	}
	values, err := h.service.GetMetadata(scope.projectID, pathParam(r, "serverID"))
	writeMetadataResult(w, r, http.StatusOK, metadataResponse{Metadata: values}, err)
}

func (h handler) changeServerMetadata(
	rule string, change func(appcompute.ActionRequest, string, map[string]string) (map[string]string, error),
) func(http.ResponseWriter, *http.Request, requestScope) {
	return func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		data, ok := readRequestBody(w, r, "server metadata")
		if !ok {
			return
		}
		values, err := parseMetadata(data, "metadata")
		if err != nil {
			writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
			return
		}
		scope, allowed := h.authorizeServer(w, r, scope, rule)
		if !allowed {
			return
		}
		saved, err := change(scope.actionRequest(), pathParam(r, "serverID"), values)
		writeMetadataResult(w, r, http.StatusOK, metadataResponse{Metadata: saved}, err)
	}
}

func writeMetadataResult(w http.ResponseWriter, r *http.Request, status int, body any, err error) {
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.Is(err, appcompute.ErrServerMetadatumNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Metadata item was not found")
	case errors.Is(err, appcompute.ErrServerMetadataState), errors.Is(err, appcompute.ErrServerLocked):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.Is(err, appcompute.ErrServerMetadataQuota):
		writeFault(w, http.StatusForbidden, "forbidden", err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to access server metadata.")
	case status == http.StatusNoContent:
		w.Header().Set("Cache-Control", "no-store")
		writeEmpty(w, status)
	default:
		writeJSON(w, status, body)
	}
}

func parseMetadata(data []byte, wrapper string) (map[string]string, error) {
	envelope, err := readUniqueObject(data)
	if err != nil || !utf8.Valid(data) || len(envelope) != 1 {
		return nil, errInvalidMetadata
	}
	return parseMetadataObject(envelope[wrapper])
}

func parseMetadataObject(raw json.RawMessage) (map[string]string, error) {
	fields, err := readUniqueObject(raw)
	if err != nil {
		return nil, errInvalidMetadata
	}
	values := make(map[string]string, len(fields))
	for key, raw := range fields {
		var value *string
		if !metadataKey.MatchString(key) || json.Unmarshal(raw, &value) != nil ||
			value == nil || utf8.RuneCountInString(*value) > 255 {
			return nil, errInvalidMetadata
		}
		values[key] = *value
	}
	return values, nil
}
