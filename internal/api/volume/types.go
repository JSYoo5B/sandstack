package volume

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var userVisibleExtraSpecs = []string{"RESKEY:availability_zones", "multiattach", "replication_enabled"}

type volumeTypeBody struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Description  *string             `json:"description"`
	IsPublic     bool                `json:"is_public"`
	LegacyPublic *bool               `json:"os-volume-type-access:is_public,omitempty"`
	ExtraSpecs   *map[string]*string `json:"extra_specs,omitempty"`
	QoSSpecsID   *nullField          `json:"qos_specs_id,omitempty"`
}

type nullField struct{ value string }

func (f nullField) MarshalJSON() ([]byte, error) {
	if f.value == "" {
		return []byte("null"), nil
	}
	return json.Marshal(f.value)
}

type volumeTypeView struct {
	extraSpecs    bool
	sensitive     bool
	qosSpecs      bool
	legacyPublic  bool
	allExtraSpecs bool
}

func (h handler) volumeTypeView(r *http.Request, projectID string) volumeTypeView {
	return volumeTypeView{
		extraSpecs:   h.allowed(r, projectID, volumeTypeExtraSpecsViewPolicy),
		sensitive:    h.allowed(r, projectID, volumeTypeReadSensitivePolicy),
		qosSpecs:     h.allowed(r, projectID, volumeTypeQoSViewPolicy),
		legacyPublic: h.allowed(r, projectID, volumeTypeAccessViewPolicy),
	}
}

func (h handler) showVolumeType(w http.ResponseWriter, r *http.Request, projectID string) {
	typeID := pathParam(r, "typeID")
	volumeType, err := h.service.GetVisibleVolumeType(h.typeViewer(r, projectID), typeID)
	switch {
	case errors.Is(err, app.ErrVolumeTypeNotFound):
		writeVolumeTypeIDNotFound(w, typeID)
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to read the volume type.")
	case h.authorize(w, r, projectID, volumeTypeGetPolicy):
		view := h.volumeTypeView(r, projectID)
		view.legacyPublic = view.legacyPublic && typeID == volumeType.ID
		writeJSON(w, http.StatusOK, struct {
			VolumeType volumeTypeBody `json:"volume_type"`
		}{VolumeType: view.describe(volumeType)})
	}
}

func (v volumeTypeView) describe(volumeType domain.VolumeType) volumeTypeBody {
	body := volumeTypeBody{
		ID:          volumeType.ID,
		Name:        volumeType.Name,
		Description: volumeType.Description,
		IsPublic:    volumeType.Public,
	}
	if v.extraSpecs || v.allExtraSpecs {
		specs := v.visibleExtraSpecs(volumeType.ExtraSpecs)
		body.ExtraSpecs = &specs
	}
	if v.qosSpecs {
		body.QoSSpecsID = &nullField{value: volumeType.QoSSpecsID}
	}
	if v.legacyPublic {
		body.LegacyPublic = &body.IsPublic
	}
	return body
}

func (v volumeTypeView) visibleExtraSpecs(specs map[string]domain.NullableText) map[string]*string {
	visible := map[string]*string{}
	for key, value := range specs {
		if v.sensitive || v.allExtraSpecs || slices.Contains(userVisibleExtraSpecs, key) {
			visible[key] = describeNullableText(value)
		}
	}
	return visible
}

func (h handler) listVolumeTypeExtraSpecs(w http.ResponseWriter, r *http.Request, projectID string) {
	typeID := pathParam(r, "typeID")
	if !h.authorize(w, r, projectID, volumeTypeExtraSpecsListPolicy) {
		return
	}
	volumeType, ok := h.requireVisibleVolumeType(w, r, projectID, typeID)
	if !ok {
		return
	}
	view := volumeTypeView{sensitive: h.allowed(r, projectID, volumeTypeReadSensitivePolicy)}
	writeJSON(w, http.StatusOK, struct {
		ExtraSpecs map[string]*string `json:"extra_specs"`
	}{ExtraSpecs: view.visibleExtraSpecs(volumeType.ExtraSpecs)})
}

func (h handler) showVolumeTypeExtraSpec(w http.ResponseWriter, r *http.Request, projectID string) {
	typeID, key := pathParam(r, "typeID"), pathParam(r, "key")
	if !h.authorize(w, r, projectID, volumeTypeExtraSpecShowPolicy) {
		return
	}
	volumeType, ok := h.requireVisibleVolumeType(w, r, projectID, typeID)
	if !ok {
		return
	}
	view := volumeTypeView{sensitive: h.allowed(r, projectID, volumeTypeReadSensitivePolicy)}
	value, found := view.visibleExtraSpecs(volumeType.ExtraSpecs)[key]
	if !found {
		writeExtraSpecNotFound(w, typeID, key)
		return
	}
	writeJSON(w, http.StatusOK, map[string]*string{key: value})
}

func (h handler) requireVisibleVolumeType(
	w http.ResponseWriter, r *http.Request, projectID, typeID string,
) (domain.VolumeType, bool) {
	volumeType, err := h.service.GetVisibleVolumeType(h.typeViewer(r, projectID), typeID)
	if err != nil || volumeType.ID != typeID {
		writeVolumeTypeIDNotFound(w, typeID)
		return domain.VolumeType{}, false
	}
	return volumeType, true
}

func writeVolumeTypeIDNotFound(w http.ResponseWriter, typeID string) {
	writeFault(w, http.StatusNotFound, "itemNotFound", "Volume type "+typeID+" could not be found.")
}

func writeExtraSpecNotFound(w http.ResponseWriter, typeID, key string) {
	writeFault(w, http.StatusNotFound, "itemNotFound",
		"Volume Type "+typeID+" has no extra specs with key "+key+".")
}
