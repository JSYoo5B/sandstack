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

	admin := h.isAdmin(r)
	options, unreadable, err := parseVolumeTypeList(query, admin)
	hidden := false
	if err == nil && !admin {
		if volumeVersion(r).AtLeast(3, 52) {
			sensitive := h.allowed(r, projectID, volumeTypeReadSensitivePolicy)
			hidden, unreadable, err = filterMemberVolumeTypes(r.URL.RawQuery, sensitive, &options)
		} else {
			_, err = removeUnknownFilters(generalFilters(orderedQuery(r.URL.RawQuery)), []string{"is_public"})
		}
	}
	if err != nil {
		writeListQueryFault(w, err)
		return
	}
	fault := applyVolumeTypeSort(r.URL.RawQuery, &options)
	if fault != nil && (!hidden || fault.message == sortParameterConflict) {
		writeFault(w, fault.status, fault.kind, fault.message)
		return
	}
	if unreadable {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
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
func parseVolumeTypeList(query url.Values, admin bool) (app.VolumeTypeListOptions, bool, error) {
	public := true
	options := app.VolumeTypeListOptions{Limit: maxDetailPageLimit, Public: &public}
	repeatedColumn, unknownColumn, unreadable := false, false, false
	for field, values := range query {
		control := slices.Contains(volumeTypeListControls, field)
		value := values[len(values)-1]
		if control {
			value = values[0]
		}
		switch field {
		case "marker":
			options.Marker = &value
		case "limit":
			limit, err := parseLimitParam(value)
			if err != nil {
				return options, false, err
			}
			options.Limit = min(limit, maxDetailPageLimit)
		case "offset":
			offset, err := parseVolumeListOffset(value)
			if err != nil {
				return options, false, err
			}
			options.Offset = offset
		}
		if !admin || control {
			unknownColumn = unknownColumn || (admin && len(values) > 1)
			continue
		}
		switch {
		case field == "is_public" || field == "extra_specs":
		case !slices.Contains(volumeTypeAttributes, field):
			unknownColumn = true
		case len(values) > 1:
			repeatedColumn = true
		}
		switch field {
		case "is_public":
			if strings.EqualFold(value, "none") {
				options.Public = nil
				continue
			}
			parsed, ok := parseStrictBool(value)
			if !ok {
				return options, false, errors.New("Invalid is_public filter [" + value + "]")
			}
			options.Public = &parsed
		case "id":
			options.ID = &value
		case "qos_specs_id":
			options.QoSSpecsID = &value
		case "name":
			options.Name = &value
		case "description":
			options.Description = &value
		case "extra_specs":
			options.ExtraSpecs = parseVolumeMetadataFilter(value)
			if len(options.ExtraSpecs) == 0 {
				options.MatchNothing = true
				unreadable = !isFilledDictionary(value)
			}
		default:
			options.MatchNothing = true
		}
	}
	switch {
	case unknownColumn:
		options.MatchNothing, unreadable = true, false
	case repeatedColumn:
		return options, false, errRepeatedTypeColumn
	}
	return options, unreadable, nil
}

// errRepeatedTypeColumn is Cinder's failure to pass a type column filter twice
// to its database query.
var errRepeatedTypeColumn = errors.New("type column filter repeated")

// filterMemberVolumeTypes applies a member's extra_specs filter. It reports
// whether the filter names a hidden spec, which Cinder answers with no types
// before it looks at the marker or the sort, and whether Cinder fails to read
// the filter.
func filterMemberVolumeTypes(rawQuery string, sensitive bool, options *app.VolumeTypeListOptions) (hidden, unreadable bool, err error) {
	filters, err := rejectInvalidFilters(generalFilters(orderedQuery(rawQuery)), "volume_type")
	if err != nil {
		return false, false, err
	}
	index := -1
	for i, param := range filters {
		if param.key == "extra_specs" {
			index = i
		}
	}
	if index < 0 {
		return false, false, nil
	}
	options.ExtraSpecs = parseVolumeMetadataFilter(filters[index].value)
	for key := range options.ExtraSpecs {
		hidden = hidden || (!sensitive && !slices.Contains(userVisibleExtraSpecs, key))
	}
	options.MatchNothing = options.MatchNothing || hidden || len(options.ExtraSpecs) == 0
	unreadable = !hidden && len(options.ExtraSpecs) == 0 && !isFilledDictionary(filters[index].value)
	return hidden, unreadable, nil
}
