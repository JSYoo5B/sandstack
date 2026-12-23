package volume

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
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

	options, err := parseVolumeTypeList(query, h.isAdmin(r))
	if err == nil && !h.isAdmin(r) && volumeVersion(r).AtLeast(3, 52) {
		err = filterMemberVolumeTypes(r.URL.RawQuery, &options)
	}
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	if fault := applyVolumeTypeSort(r.URL.RawQuery, &options); fault != nil {
		writeFault(w, fault.status, fault.kind, fault.message)
		return
	}
	options.Viewer = h.typeViewer(r, projectID)
	page := h.service.ListVolumeTypesPage(options)
	view := h.volumeTypeView(r, projectID)
	response := volumeTypesResponse{
		VolumeTypes: make([]volumeTypeBody, len(page.Types)),
		Links:       h.detailListLinks(r, query, Path+projectLinkPath(r)+"/types", page.NextMarker),
	}
	for i, volumeType := range page.Types {
		response.VolumeTypes[i] = view.describe(volumeType)
	}
	writeJSON(w, http.StatusOK, response)
}

var volumeTypeAttributes = []string{
	"created_at", "updated_at", "deleted_at", "deleted", "id", "name", "description", "is_public",
	"qos_specs_id",
}

func applyVolumeTypeSort(rawQuery string, options *app.VolumeTypeListOptions) *messageFault {
	keys, directions, fault := messageSortParams(orderedQuery(rawQuery))
	if fault == nil {
		fault = checkSortDirections(directions)
	}
	if fault == nil && !options.MatchNothing {
		fault = checkSortKeys(keys, volumeTypeAttributes)
	}
	if fault != nil {
		return fault
	}
	options.SortKeys, options.SortDirs = keys, directions
	return nil
}

var volumeTypeListControls = []string{"marker", "limit", "offset", "sort", "sort_key", "sort_dir"}

// parseVolumeTypeList applies Cinder's type list filters. A project member
// always lists public types and its accessible private types; an admin may
// choose with is_public and filter on type columns.
func parseVolumeTypeList(query url.Values, admin bool) (app.VolumeTypeListOptions, error) {
	public := true
	options := app.VolumeTypeListOptions{Limit: maxDetailPageLimit, Public: &public}
	for field, values := range query {
		if len(values) != 1 {
			return options, errors.New("volume type list parameters accept one value each")
		}
		value := values[0]
		switch field {
		case "marker":
			options.Marker = &value
		case "limit":
			limit, err := parseLimitParam(value)
			if err != nil {
				return options, err
			}
			options.Limit = min(limit, maxDetailPageLimit)
		case "offset":
			offset, err := parseVolumeListOffset(value)
			if err != nil {
				return options, err
			}
			options.Offset = offset
		}
		if !admin || slices.Contains(volumeTypeListControls, field) {
			continue
		}
		switch field {
		case "is_public":
			if strings.EqualFold(value, "none") {
				options.Public = nil
				continue
			}
			parsed, ok := parseStrictBool(value)
			if !ok {
				return options, errors.New("Invalid is_public filter [" + value + "]")
			}
			options.Public = &parsed
		case "name":
			options.Name = &value
		case "description":
			options.Description = &value
		case "extra_specs":
			options.ExtraSpecs = parseVolumeMetadataFilter(value)
			if len(options.ExtraSpecs) == 0 {
				options.MatchNothing = true
			}
		default:
			options.MatchNothing = true
		}
	}
	return options, nil
}

func filterMemberVolumeTypes(rawQuery string, options *app.VolumeTypeListOptions) error {
	filters, err := rejectInvalidFilters(generalFilters(orderedQuery(rawQuery)), "volume_type")
	if err != nil {
		return err
	}
	raw, ok := firstQueryValue(filters, "extra_specs")
	if !ok {
		return nil
	}
	options.ExtraSpecs = parseVolumeMetadataFilter(raw)
	for key := range options.ExtraSpecs {
		if !slices.Contains(userVisibleExtraSpecs, key) {
			options.MatchNothing = true
		}
	}
	if len(options.ExtraSpecs) == 0 {
		options.MatchNothing = true
	}
	return nil
}
