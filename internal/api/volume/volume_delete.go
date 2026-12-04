package volume

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const forceDeletePolicy = "volume:force_delete"

var (
	forceTrueValues  = []string{"1", "t", "true", "on", "y", "yes"}
	forceFalseValues = []string{"0", "f", "false", "off", "n", "no"}
)

func (h handler) deleteVolumeByVersion(w http.ResponseWriter, r *http.Request, projectID string) {
	query, _ := url.ParseQuery(r.URL.RawQuery)
	cascade, ok := queryBool(w, query, "cascade")
	if !ok {
		return
	}
	force := false
	if volumeVersion(r).AtLeast(3, 23) {
		if force, ok = queryBool(w, query, "force"); !ok {
			return
		}
	}
	if !force {
		h.deleteVolume(w, r, projectID, cascade)
		return
	}

	_, err := h.service.Lookup(projectID, pathParam(r, "volumeID"))
	switch {
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, pathParam(r, "volumeID"))
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to delete the volume.")
	default:
		writePolicyRefusal(w, forceDeletePolicy)
	}
}

func queryBool(w http.ResponseWriter, query url.Values, key string) (bool, bool) {
	values := query[key]
	if len(values) == 0 {
		return false, true
	}
	value := values[len(values)-1]
	lowered := strings.ToLower(value)
	if !slices.Contains(forceTrueValues, lowered) && !slices.Contains(forceFalseValues, lowered) {
		writeFault(w, http.StatusBadRequest, "badRequest", "Value '"+value+"' for '"+key+"' is not a boolean.")
		return false, false
	}
	return slices.Contains(forceTrueValues, lowered), true
}
