package volume

import (
	"net/http"
	"slices"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

const malformedBodyMessage = "Malformed request body"

type groupAction struct {
	name       string
	major      int
	minor      int
	schema     jsonSchema
	collection bool
}

type groupListSpec struct {
	resource      string
	attributes    []string
	dropped       []string
	extraFilters  []string
	filtersFirst  bool
	missingMarker func(string) string
	knownMarker   func(string) bool
}

func readGroupBody(w http.ResponseWriter, r *http.Request) (*jsonValue, bool) {
	data, ok := readJSONBody(w, r, "group")
	if !ok {
		return nil, false
	}
	body, ok := decodeJSONValue(data)
	if !ok {
		writeFault(w, http.StatusBadRequest, "badRequest", malformedBodyMessage)
		return nil, false
	}
	return body, true
}

func checkGroupBody(w http.ResponseWriter, r *http.Request, major, minor int, schema jsonSchema) (*jsonValue, bool) {
	body, ok := readGroupBody(w, r)
	if !ok || !versionAllows(w, r, major, minor) {
		return nil, false
	}
	if fault := schema.validate(body); fault != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", fault.String())
		return nil, false
	}
	return body, true
}

func checkGroupAction(
	w http.ResponseWriter, r *http.Request, actions []groupAction, collection bool,
) (string, *jsonValue, bool) {
	data, ok := readJSONBody(w, r, "group")
	if !ok || !checkActionPeek(w, r, pathParam(r, "projectID"), data) {
		return "", nil, false
	}
	body, ok := decodeJSONValue(data)
	if !ok {
		writeFault(w, http.StatusBadRequest, "badRequest", malformedBodyMessage)
		return "", nil, false
	}
	if body.kind != kindObject || len(body.keys) != 1 {
		writeFault(w, http.StatusBadRequest, "badRequest", malformedBodyMessage)
		return "", nil, false
	}
	name := body.keys[0]
	index := slices.IndexFunc(actions, func(action groupAction) bool { return action.name == name })
	if index < 0 {
		writeFault(w, http.StatusBadRequest, "badRequest", "There is no such action: "+name+
			". Verify the request body and Content-Type header and try again.")
		return "", nil, false
	}
	action := actions[index]
	if !versionAllows(w, r, action.major, action.minor) {
		return "", nil, false
	}
	if fault := action.schema.validate(body); fault != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", fault.String())
		return "", nil, false
	}
	if action.collection != collection {
		writeFault(w, http.StatusBadRequest, "badRequest", malformedRequestMessage)
		return "", nil, false
	}
	return name, body.fields[name], true
}

func checkGroupListQuery(params []queryParam, version Version, spec groupListSpec) *messageFault {
	if limit, ok := messageQueryParam(params, "limit"); ok {
		canonical, valid := integers.Parse(limit)
		if !valid {
			return badMessageQuery("limit param must be an integer")
		}
		if strings.HasPrefix(canonical, "-") {
			return badMessageQuery("limit param must be positive")
		}
	}
	marker, hasMarker := messageQueryParam(params, "marker")
	if offset, ok := messageQueryParam(params, "offset"); ok {
		if _, err := parseVolumeListOffset(offset); err != nil {
			return badMessageQuery(err.Error())
		}
	}
	sortKeys, sortDirs, fault := messageSortParams(params)
	if fault != nil {
		return fault
	}
	filters := generalFilters(params)
	for _, key := range spec.dropped {
		filters = withoutFirstParam(filters, key)
	}
	if version.AtLeast(3, 31) {
		var err error
		if filters, err = rejectInvalidFilters(filters, spec.resource); err != nil {
			return badMessageQuery(err.Error())
		}
	}
	filtersMatch := groupFiltersMatch(filters, spec)
	if spec.filtersFirst && !filtersMatch {
		return nil
	}
	if fault := checkSortDirections(sortDirs); fault != nil {
		return fault
	}
	if !filtersMatch {
		return nil
	}
	if hasMarker && (spec.knownMarker == nil || !spec.knownMarker(marker)) {
		return &messageFault{status: http.StatusNotFound, kind: "itemNotFound", message: spec.missingMarker(marker)}
	}
	return checkSortKeys(sortKeys, spec.attributes)
}

func groupFiltersMatch(filters []queryParam, spec groupListSpec) bool {
	return !slices.ContainsFunc(filters, func(filter queryParam) bool {
		key := strings.TrimRight(filter.key, "~")
		return key == "metadata" || !slices.Contains(spec.attributes, key) && !slices.Contains(spec.extraFilters, key)
	})
}

func checkSortDirections(sortDirs []string) *messageFault {
	for _, dir := range sortDirs {
		if dir != "asc" && dir != "desc" {
			return badMessageQuery("Invalid input received: Unknown sort direction, must be 'desc' or 'asc'.")
		}
	}
	return nil
}

func checkSortKeys(sortKeys, attributes []string) *messageFault {
	for _, key := range sortKeys {
		if !slices.Contains(attributes, key) {
			return badMessageQuery("Invalid input received: Invalid sort key")
		}
	}
	return nil
}
