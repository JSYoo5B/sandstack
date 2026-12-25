package volume

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const forceDeletePolicy = "volume:force_delete"

var (
	forceTrueValues  = []string{"1", "t", "true", "on", "y", "yes"}
	forceFalseValues = []string{"0", "f", "false", "off", "n", "no"}
)

func (h handler) deleteVolumeByVersion(w http.ResponseWriter, r *http.Request, projectID string) {
	if refuseUndecodableQuery(w, r) {
		return
	}
	query := webob.Query(r.URL.RawQuery)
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
	volumeID := pathParam(r, "volumeID")
	if h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, forceDeletePolicy, volumeDeletePolicy) {
		writeForceDeleteVolume(w, volumeID, h.service.ForceDeleteVolume(projectID, volumeID, cascade), writeEmptyBody)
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
