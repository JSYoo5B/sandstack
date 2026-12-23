package volume

import (
	"encoding/json"
	"net/http"
)

const apiBinary = "cinder-api"

// The sandbox has no loggers, so an accepted level changes nothing.
func (h handler) setLogLevels(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readSchemaBody(w, r)
	if !ok || !versionAllows(w, r, 3, 32) || !validateBody(w, body, setLogSchema) ||
		!h.authorize(w, r, projectID, servicesUpdatePolicy) {
		return
	}
	var params struct {
		Binary string  `json:"binary"`
		Level  *string `json:"level"`
	}
	if err := json.Unmarshal(body, &params); err != nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return
	}
	switch params.Binary {
	case "", "*", apiBinary:
		if params.Level == nil {
			writeInvalidInput(w, " is not a valid log level.")
			return
		}
	}
	writeEmptyBody(w, http.StatusAccepted)
}
