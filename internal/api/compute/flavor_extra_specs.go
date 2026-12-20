package compute

import (
	"fmt"
	"net/http"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

var (
	extraSpecKeyPattern = anchoredPattern("^[a-zA-Z0-9-_:. ]{1,255}$", `^[a-zA-Z0-9_:. -]{1,255}$`)
	extraSpecsMetadata  = schema{
		typeRule("object"),
		patternPropertiesRule(extraSpecKeyPattern, schema{typeRule("string", "number"), maxLengthRule(255)}),
		closedPatternRule(extraSpecKeyPattern),
	}
	extraSpecsCreateSchema = schema{
		typeRule("object"),
		propertiesRule(property{"extra_specs", extraSpecsMetadata}),
		requiredRule("extra_specs"),
		closedRule("extra_specs"),
	}
	extraSpecUpdateSchema = append(append(schema{}, extraSpecsMetadata...), minPropertiesRule(1), maxPropertiesRule(1))
)

func (h handler) listFlavorExtraSpecs(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !h.authorizeProject(w, scope, flavorExtraSpecsIndexRule) {
		return
	}
	specs, ok := h.readFlavorExtraSpecs(w, r, scope)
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
	specs, ok := h.readFlavorExtraSpecs(w, r, scope)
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

func (h handler) readFlavorExtraSpecs(w http.ResponseWriter, r *http.Request, scope requestScope) (map[string]string, bool) {
	specs, err := h.service.FlavorExtraSpecs(scope.flavorAccess(), pathParam(r, "flavorID"))
	if err != nil {
		writeFlavorError(w, err)
		return nil, false
	}
	return specs, true
}

func (h handler) createFlavorExtraSpecs(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "flavor extra specs")
	if !ok || !validateNovaBody(w, body, extraSpecsCreateSchema) {
		return
	}
	if !h.authorize(w, scope, "os_compute_api:os-flavor-extra-specs:create", policy.Target{}) {
		return
	}
	h.mergeFlavorExtraSpecs(w, r, scope, body.fields["extra_specs"], body)
}

func (h handler) updateFlavorExtraSpec(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "flavor extra spec")
	if !ok || !validateNovaBody(w, body, extraSpecUpdateSchema) {
		return
	}
	if !h.authorize(w, scope, "os_compute_api:os-flavor-extra-specs:update", policy.Target{}) {
		return
	}
	if message, ok := extraSpecValueError(body, scope.version); !ok {
		writeFault(w, http.StatusBadRequest, "badRequest", message)
		return
	}
	if _, ok := body.field(pathParam(r, "extraSpecKey")); !ok {
		writeFault(w, http.StatusBadRequest, "badRequest", "Request body and URI mismatch")
		return
	}
	h.mergeFlavorExtraSpecs(w, r, scope, body, body)
}

func (h handler) mergeFlavorExtraSpecs(
	w http.ResponseWriter, r *http.Request, scope requestScope, specs, response pyValue,
) {
	if message, ok := extraSpecValueError(specs, scope.version); !ok {
		writeFault(w, http.StatusBadRequest, "badRequest", message)
		return
	}
	values := make(map[string]string, len(specs.keys))
	for _, key := range specs.keys {
		values[key] = specs.fields[key].str()
	}
	if err := h.service.MergeFlavorExtraSpecs(scope.flavorAccess(), pathParam(r, "flavorID"), values); err != nil {
		writeFlavorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func extraSpecValueError(specs pyValue, version microversion) (string, bool) {
	for _, key := range specs.keys {
		value := specs.fields[key]
		if length := utf8.RuneCountInString(value.str()); value.isNumber() && length > 255 {
			return fmt.Sprintf("extra_specs value has %d characters, more than 255.", length), false
		}
		if version.atLeast(flavorExtraSpecValidationVersion) {
			if message, ok := validateFlavorExtraSpec(key, value.str()); !ok {
				return message, false
			}
		}
	}
	return "", true
}

func (h handler) deleteFlavorExtraSpec(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !h.authorize(w, scope, "os_compute_api:os-flavor-extra-specs:delete", policy.Target{}) {
		return
	}
	err := h.service.DeleteFlavorExtraSpec(scope.flavorAccess(), pathParam(r, "flavorID"), pathParam(r, "extraSpecKey"))
	if err != nil {
		writeFlavorError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeEmpty(w, http.StatusOK)
}
