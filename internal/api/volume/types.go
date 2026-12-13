package volume

import (
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

type volumeTypeBody struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Description  *string           `json:"description"`
	IsPublic     bool              `json:"is_public"`
	LegacyPublic *bool             `json:"os-volume-type-access:is_public,omitempty"`
	ExtraSpecs   map[string]string `json:"extra_specs"`
}

func (h handler) showVolumeType(w http.ResponseWriter, r *http.Request, projectID string) {
	typeID := pathParam(r, "typeID")
	volumeType, err := h.service.GetVolumeType(typeID)
	switch {
	case errors.Is(err, app.ErrVolumeTypeNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Volume type "+typeID+" could not be found.")
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to read the volume type.")
	case h.authorize(w, r, projectID, volumeTypeGetPolicy):
		writeJSON(w, http.StatusOK, struct {
			VolumeType volumeTypeBody `json:"volume_type"`
		}{VolumeType: describeVolumeType(volumeType, typeID == volumeType.ID)})
	}
}

func describeVolumeType(volumeType domain.VolumeType, legacyPublic bool) volumeTypeBody {
	body := volumeTypeBody{
		ID:          volumeType.ID,
		Name:        volumeType.Name,
		Description: volumeType.Description,
		IsPublic:    volumeType.Public,
		ExtraSpecs:  map[string]string{},
	}
	if legacyPublic {
		body.LegacyPublic = &body.IsPublic
	}
	return body
}

func (h handler) listVolumeTypeExtraSpecs(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, volumeTypeExtraSpecsListPolicy) ||
		!h.requireConcreteVolumeType(w, pathParam(r, "typeID")) {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		ExtraSpecs map[string]string `json:"extra_specs"`
	}{ExtraSpecs: map[string]string{}})
}

func (h handler) showVolumeTypeExtraSpec(w http.ResponseWriter, r *http.Request, projectID string) {
	typeID := pathParam(r, "typeID")
	if !h.authorize(w, r, projectID, volumeTypeExtraSpecShowPolicy) || !h.requireConcreteVolumeType(w, typeID) {
		return
	}
	writeFault(w, http.StatusNotFound, "itemNotFound",
		"Volume Type "+typeID+" has no extra specs with key "+pathParam(r, "key")+".")
}

func (h handler) requireConcreteVolumeType(w http.ResponseWriter, typeID string) bool {
	volumeType, err := h.service.GetVolumeType(typeID)
	if err != nil || volumeType.ID != typeID {
		writeFault(w, http.StatusNotFound, "itemNotFound", "Volume type "+typeID+" could not be found.")
		return false
	}
	return true
}
