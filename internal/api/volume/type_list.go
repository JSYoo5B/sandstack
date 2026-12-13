package volume

import (
	"errors"
	"net/http"
	"net/url"
)

type volumeTypesResponse struct {
	VolumeTypes []volumeTypeBody `json:"volume_types"`
	Links       []volumeLink     `json:"volume_type_links,omitempty"`
}

func (h handler) listVolumeTypes(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, volumeTypeGetAllPolicy) {
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", "The volume type list query is malformed.")
		return
	}

	marker, limit, offset, err := parseVolumeTypeList(query)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	page := h.service.ListVolumeTypesPage(marker, limit, offset)
	response := volumeTypesResponse{
		VolumeTypes: make([]volumeTypeBody, len(page.Types)),
		Links:       h.detailListLinks(r, query, Path+"/"+projectID+"/types", page.NextMarker),
	}
	for i, volumeType := range page.Types {
		response.VolumeTypes[i] = describeVolumeType(volumeType, true)
	}
	writeJSON(w, http.StatusOK, response)
}

func parseVolumeTypeList(query url.Values) (*string, int, int, error) {
	var marker *string
	limit, offset := maxDetailPageLimit, 0
	for field, values := range query {
		if len(values) != 1 {
			return nil, 0, 0, errors.New("volume type list parameters accept one value each")
		}
		switch field {
		case "is_public", "name", "description":
			// Baseline Cinder applies the project member's visibility and ignores these filters.
		case "marker":
			marker = &values[0]
		case "limit":
			value, err := parseLimitParam(values[0])
			if err != nil {
				return nil, 0, 0, err
			}
			limit = min(value, maxDetailPageLimit)
		case "offset":
			value, err := parseVolumeListOffset(values[0])
			if err != nil {
				return nil, 0, 0, err
			}
			offset = value
		}
	}
	return marker, limit, offset, nil
}
