package compute

import (
	"errors"
	"fmt"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
)

func (h handler) listFlavorExtraSpecs(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !h.authorizeProject(w, scope, "os_compute_api:os-flavor-extra-specs:index") {
		return
	}
	specs, ok := h.readFlavorExtraSpecs(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		ExtraSpecs map[string]string `json:"extra_specs"`
	}{ExtraSpecs: specs})
}

func (h handler) showFlavorExtraSpec(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !h.authorizeProject(w, scope, "os_compute_api:os-flavor-extra-specs:show") {
		return
	}
	specs, ok := h.readFlavorExtraSpecs(w, r)
	if !ok {
		return
	}
	key := pathParam(r, "extraSpecKey")
	value, exists := specs[key]
	if !exists {
		writeFault(w, http.StatusNotFound, "itemNotFound",
			fmt.Sprintf("Flavor %s has no extra specs with key %s.", pathParam(r, "flavorID"), key))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{key: value})
}

func (h handler) readFlavorExtraSpecs(w http.ResponseWriter, r *http.Request) (map[string]string, bool) {
	flavorID := pathParam(r, "flavorID")
	specs, err := h.service.FlavorExtraSpecs(flavorID)
	if errors.Is(err, app.ErrFlavorNotFound) {
		writeFault(w, http.StatusNotFound, "itemNotFound", fmt.Sprintf("Flavor %s could not be found.", flavorID))
		return nil, false
	}
	if err != nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to read flavor extra specs.")
		return nil, false
	}
	return specs, true
}
