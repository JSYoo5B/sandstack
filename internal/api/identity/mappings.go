package identity

import (
	"net/http"
	"strings"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/go-chi/chi/v5"
)

const mappingsPath = identityPath + "/OS-FEDERATION/mappings"

func registerMappings(router chi.Router, h handler) {
	getAndHead(router, mappingsPath, h.listMappings)
	memberPath := mappingsPath + "/{mappingID}"
	// Flask's string path converter does not accept a decoded slash. Preserve
	// that resource boundary while allowing literal percent escapes once decoded.
	member := router.With(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(pathParam(r, "mappingID"), "/") {
				http.NotFound(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	getAndHead(member, memberPath, h.getMapping)
	member.Put(memberPath, h.createMapping)
	member.Patch(memberPath, h.updateMapping)
	member.Delete(memberPath, h.deleteMapping)
}

func (h handler) listMappings(w http.ResponseWriter, r *http.Request) {
	records, err := h.service.ListMappings(authToken(r))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_mappings", "Unable to list mappings.")
		return
	}
	bodies := make([]map[string]any, 0, len(records))
	for _, record := range records {
		bodies = append(bodies, h.mappingBody(r, record))
	}
	writeJSON(w, r, http.StatusOK, struct {
		Mappings []map[string]any `json:"mappings"`
		Links    projectListLinks `json:"links"`
	}{bodies, projectListLinks{Self: h.requestURL(r)}})
}

func (h handler) getMapping(w http.ResponseWriter, r *http.Request) {
	record, err := h.service.GetMapping(authToken(r), pathParam(r, "mappingID"))
	h.writeMapping(w, r, http.StatusOK, record, err, "identity:get_mapping")
}

func (h handler) createMapping(w http.ResponseWriter, r *http.Request) {
	body, check := mappingRequest(w, r)
	record, err := h.service.CreateMapping(authToken(r), pathParam(r, "mappingID"), body, check)
	h.writeMapping(w, r, http.StatusCreated, record, err, "identity:create_mapping")
}

func (h handler) updateMapping(w http.ResponseWriter, r *http.Request) {
	body, check := mappingRequest(w, r)
	record, err := h.service.UpdateMapping(authToken(r), pathParam(r, "mappingID"), body, check)
	h.writeMapping(w, r, http.StatusOK, record, err, "identity:update_mapping")
}

func (h handler) deleteMapping(w http.ResponseWriter, r *http.Request) {
	err := h.service.DeleteMapping(authToken(r), pathParam(r, "mappingID"))
	h.writeNoContent(w, r, err, "identity:delete_mapping")
}

func (h handler) mappingBody(r *http.Request, record domainidentity.Mapping) map[string]any {
	return map[string]any{
		"id": record.ID, "rules": record.Rules, "schema_version": record.SchemaVersion,
		// The native wrapper joins the raw custom ID without URI escaping.
		"links": projectLinks{Self: h.endpointURL(r, mappingsPath) + "/" + record.ID},
	}
}

func (h handler) writeMapping(
	w http.ResponseWriter, r *http.Request, status int, record domainidentity.Mapping, err error, action string,
) {
	if err != nil {
		h.writeServiceError(w, r, err, action, "Unable to manage the mapping.")
		return
	}
	writeJSON(w, r, status, map[string]any{"mapping": h.mappingBody(r, record)})
}

func mappingRequest(w http.ResponseWriter, r *http.Request) (map[string]any, func() error) {
	raw, readCheck := readLegacyMember(w, r, "mapping")
	normalized, isObject := normalizeLegacyMember(raw)
	var version string
	var versionError error
	if isObject {
		value, exists := normalized.get("schema_version")
		if !legacyJSONTruthy(value) {
			value = "1.0"
			if !exists {
				normalized.keys = append(normalized.keys, "schema_version")
			}
			normalized.values["schema_version"] = value
		}
		version, versionError = mappingSchemaVersion(value)
	}
	body, _ := plainLegacyValue(normalized).(map[string]any)
	return body, func() error {
		if readCheck != nil {
			return readCheck()
		}
		if !isObject {
			return appidentity.ErrUnexpected
		}
		if versionError != nil {
			return versionError
		}
		return validateMappingSchema(version, normalized)
	}
}

func mappingSchemaVersion(value any) (string, error) {
	switch value := value.(type) {
	case string:
		if value == "1.0" || value == "2.0" || value == "3.0" {
			return value, nil
		}
	case []any:
		return "", appidentity.ValidationError{Message: "unhashable type: 'list'"}
	case *object:
		return "", appidentity.ValidationError{Message: "unhashable type: 'dict'"}
	}
	// The native schema registry indexes the selected version before validating.
	return "", appidentity.ErrUnexpected
}
