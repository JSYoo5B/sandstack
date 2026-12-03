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
	query, err := url.ParseQuery(r.URL.RawQuery)
	if !volumeVersion(r).AtLeast(3, 23) || err != nil || !onlyForceQuery(query) {
		withoutQuery(h.deleteVolume)(w, r, projectID)
		return
	}
	force := false
	if values := query["force"]; len(values) > 0 {
		value := values[len(values)-1]
		lowered := strings.ToLower(value)
		if !slices.Contains(forceTrueValues, lowered) && !slices.Contains(forceFalseValues, lowered) {
			writeFault(w, http.StatusBadRequest, "badRequest", "Value '"+value+"' for 'force' is not a boolean.")
			return
		}
		force = slices.Contains(forceTrueValues, lowered)
	}
	if !force {
		h.deleteVolume(w, r, projectID)
		return
	}

	_, err = h.service.Lookup(projectID, pathParam(r, "volumeID"))
	switch {
	case errors.Is(err, app.ErrVolumeNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "The volume could not be found.")
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to delete the volume.")
	default:
		writePolicyRefusal(w, forceDeletePolicy)
	}
}

func onlyForceQuery(query url.Values) bool {
	for key := range query {
		if key != "force" {
			return false
		}
	}
	return true
}
