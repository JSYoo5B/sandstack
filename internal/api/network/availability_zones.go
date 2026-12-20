package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

const (
	availabilityZoneHintsField = "availability_zone_hints"
	maxAvailabilityZoneHintsDB = 255
)

type availabilityZoneBody struct {
	Name     string `json:"name"`
	Resource string `json:"resource"`
	State    string `json:"state"`
}

type availabilityZoneHintsError struct {
	kind    string
	message string
}

func (e availabilityZoneHintsError) Error() string {
	return e.message
}

var errReadOnlyAvailabilityZoneHints error = availabilityZoneHintsError{
	kind:    "HTTPBadRequest",
	message: "Cannot update read-only attribute " + availabilityZoneHintsField,
}

func invalidAvailabilityZoneHints(reason string) error {
	return availabilityZoneHintsError{
		kind:    "HTTPBadRequest",
		message: "Invalid input for " + availabilityZoneHintsField + ". Reason: " + reason + ".",
	}
}

func parseAvailabilityZoneHints(raw json.RawMessage) ([]string, error) {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || items == nil {
		return nil, invalidAvailabilityZoneHints(fmt.Sprintf("'%s' is not a list", pythonText(raw)))
	}
	hints := make([]string, len(items))
	var invalid json.RawMessage
	for i, item := range items {
		if invalid == nil && !decodeCreateField(item, &hints[i]) {
			invalid = item
		}
	}
	if invalid == nil {
		if duplicates := duplicateHints(hints); len(duplicates) > 0 {
			return nil, invalidAvailabilityZoneHints(
				"Duplicate items in the list: '" + strings.Join(duplicates, ", ") + "'")
		}
	}
	if invalid != nil {
		return nil, invalidAvailabilityZoneHints(fmt.Sprintf("'%s' is not a valid string", pythonText(invalid)))
	}
	if pythonJSONListLength(hints) > maxAvailabilityZoneHintsDB {
		return nil, availabilityZoneHintsError{
			kind:    "InvalidInput",
			message: "Invalid input for operation: Too many availability_zone_hints specified.",
		}
	}
	return hints, nil
}

func duplicateHints(hints []string) []string {
	seen := make(map[string]int, len(hints))
	var duplicates []string
	for _, hint := range hints {
		seen[hint]++
		if seen[hint] == 2 {
			duplicates = append(duplicates, hint)
		}
	}
	return duplicates
}

func pythonJSONListLength(values []string) int {
	length := len("[]")
	for i, value := range values {
		if i > 0 {
			length += len(", ")
		}
		length += len(`""`)
		for _, r := range value {
			switch {
			case r == '"' || r == '\\' || r == '\b' || r == '\f' || r == '\n' || r == '\r' || r == '\t':
				length += 2
			case r < 0x20 || r == utf8.RuneError || (r >= 0x7f && r <= 0xffff):
				length += 6
			case r > 0xffff:
				length += 12
			default:
				length++
			}
		}
	}
	return length
}

func writeAvailabilityZoneError(w http.ResponseWriter, err error) bool {
	var hintsError availabilityZoneHintsError
	if errors.As(err, &hintsError) {
		writeError(w, http.StatusBadRequest, hintsError.kind, hintsError.message)
		return true
	}
	var missing app.AvailabilityZoneNotFoundError
	if errors.As(err, &missing) {
		writeError(w, http.StatusNotFound, "AvailabilityZoneNotFound",
			"AvailabilityZone "+missing.Name+" could not be found.")
		return true
	}
	return false
}

func invalidAvailabilityZoneFilters(rawQuery string) []string {
	var invalid []string
	for pair := range strings.SplitSeq(rawQuery, "&") {
		key, _, _ := strings.Cut(pair, "=")
		key, err := url.QueryUnescape(key)
		if err != nil || pair == "" || slices.Contains(invalid, key) {
			continue
		}
		switch key {
		case "name", "resource", "state", "fields":
		default:
			invalid = append(invalid, key)
		}
	}
	return invalid
}

func pythonStringList(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = pythonString(value)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

func (h handler) listAvailabilityZones(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The availability zone list query is malformed.")
		return
	}
	for _, field := range []string{"sort_key", "sort_dir", "limit", "marker", "page_reverse"} {
		if query.Has(field) {
			writeError(w, http.StatusBadRequest, "BadRequest",
				"Availability zone lists accept only name, resource, and state query parameters.")
			return
		}
	}
	if invalid := invalidAvailabilityZoneFilters(r.URL.RawQuery); len(invalid) > 0 {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", pythonStringList(invalid)+
			" is invalid attribute for filtering")
		return
	}

	zones := h.service.ListAvailabilityZones(app.AvailabilityZoneFilter{
		Names: query["name"], Resources: query["resource"], States: query["state"],
	})

	response := struct {
		AvailabilityZones []any `json:"availability_zones"`
	}{AvailabilityZones: make([]any, 0, len(zones))}
	fields := requestedFields(query)
	caller := h.policyCaller(r)
	for _, zone := range zones {
		if caller.allowed("get_availability_zone", policy.Target{"project_id": projectID}) {
			response.AvailabilityZones = append(response.AvailabilityZones,
				selectFields(availabilityZoneBody(zone), fields))
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func describeAvailabilityZoneHints(hints []string) []string {
	if hints == nil {
		return []string{}
	}
	return hints
}
