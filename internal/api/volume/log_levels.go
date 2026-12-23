package volume

import (
	"encoding/json"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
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

type logLevelReport struct {
	Host   string            `json:"host"`
	Binary string            `json:"binary"`
	Levels map[string]string `json:"levels"`
}

// Every service is up and none has a logger, so each reports no levels.
//
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/services.py#L170-L240
func (h handler) getLogLevels(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readSchemaBody(w, r)
	if !ok || !versionAllows(w, r, 3, 32) || !validateBody(w, body, getLogSchema) ||
		!h.authorize(w, r, projectID, servicesUpdatePolicy) {
		return
	}
	var params struct {
		Binary string `json:"binary"`
		Server string `json:"server"`
	}
	if err := json.Unmarshal(body, &params); err != nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return
	}
	every := params.Binary == "" || params.Binary == "*"
	reports := []logLevelReport{}
	if (every || params.Binary == apiBinary) && (params.Server == "" || params.Server == app.VolumeNodeHost) {
		reports = append(reports, logLevelReport{app.VolumeNodeHost, apiBinary, map[string]string{}})
	}
	for _, service := range h.service.BlockServices() {
		if params.Binary == apiBinary || (!every && service.Binary != params.Binary) ||
			(params.Server != "" && !app.MatchesServiceHost(service.Host, params.Server)) {
			continue
		}
		reports = append(reports, logLevelReport{service.Host, service.Binary, map[string]string{}})
	}
	writeJSON(w, http.StatusOK, map[string]any{"log_levels": reports})
}
