package compute

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/JSYoo5B/sandstack/internal/app/policy"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

const maxFlavorRxTxFactor = 3.40282e+38

var (
	flavorIDCharacters = regexp.MustCompile(`^[a-zA-Z0-9. _-]+$`)
	flavorIDPattern    = textPattern{
		source: "^(?! )[a-zA-Z0-9. _-]+(?<! )$",
		match: func(text string) bool {
			if text != "\n" {
				text = strings.TrimSuffix(text, "\n")
			}
			return flavorIDCharacters.MatchString(text) &&
				!strings.HasPrefix(text, " ") && !strings.HasSuffix(text, " ")
		},
	}
	digitsPattern     = anchoredPattern("^[0-9]+$", `^[0-9]+$`)
	rxtxPattern       = anchoredPattern(`^[0-9]+(\.[0-9]+)?$`, `^[0-9]+(\.[0-9]+)?$`)
	flavorPositive    = flavorParameter(1)
	flavorNonNegative = flavorParameter(0)
	booleanParameter  = schema{
		typeRule("boolean", "string"),
		enumRule(pythonBooleans()...),
	}
	flavorDescription = schema{
		typeRule("string", "null"),
		minLengthRule(0),
		maxLengthRule(65535),
		patternRule(novaDescriptionPattern),
	}
)

func flavorParameter(minimum int) schema {
	return schema{
		typeRule("integer", "string"),
		patternRule(digitsPattern),
		minimumRule(float64(minimum), strconv.Itoa(minimum)),
		maximumRule(0x7FFFFFFF, "2147483647"),
	}
}

func pythonBooleans() []pyValue {
	values := []pyValue{{kind: pyBool, flag: true}}
	for _, text := range []string{"True", "TRUE", "true", "1", "ON", "On", "on", "YES", "Yes", "yes"} {
		values = append(values, pyValue{kind: pyString, text: text})
	}
	values = append(values, pyValue{kind: pyBool})
	for _, text := range []string{"False", "FALSE", "false", "0", "OFF", "Off", "off", "NO", "No", "no"} {
		values = append(values, pyValue{kind: pyString, text: text})
	}
	return values
}

func flavorCreateSchema(version microversion) schema {
	properties := []property{
		{"name", schema{typeRule("string"), nameFormatRule(), minLengthRule(1), maxLengthRule(255)}},
		{"id", schema{
			typeRule("string", "number", "null"), minLengthRule(1), maxLengthRule(255), patternRule(flavorIDPattern),
		}},
		{"ram", flavorPositive},
		{"vcpus", flavorPositive},
		{"disk", flavorNonNegative},
		{"OS-FLV-EXT-DATA:ephemeral", flavorNonNegative},
		{"swap", flavorNonNegative},
		{"rxtx_factor", schema{
			typeRule("number", "string"),
			patternRule(rxtxPattern),
			exclusiveMinimumRule(0, "0"),
			maximumRule(maxFlavorRxTxFactor, "3.40282e+38"),
		}},
		{"os-flavor-access:is_public", booleanParameter},
	}
	if version.atLeast(flavorCleanupVersion) {
		properties = slices.DeleteFunc(properties, func(item property) bool { return item.name == "rxtx_factor" })
	}
	if version.atLeast(55) {
		properties = append(properties, property{"description", flavorDescription})
	}
	names := make([]string, len(properties))
	for i, property := range properties {
		names[i] = property.name
	}
	flavor := schema{
		typeRule("object"),
		propertiesRule(properties...),
		requiredRule("name", "ram", "vcpus", "disk"),
		closedRule(names...),
	}
	return envelopeSchema("flavor", flavor)
}

var flavorUpdateSchema = envelopeSchema("flavor", schema{
	typeRule("object"),
	propertiesRule(property{"description", flavorDescription}),
	requiredRule("description"),
	closedRule("description"),
})

func envelopeSchema(name string, inner schema) schema {
	return schema{
		typeRule("object"),
		propertiesRule(property{name, inner}),
		requiredRule(name),
		closedRule(name),
	}
}

func readNovaBody(w http.ResponseWriter, r *http.Request, operation string) (pyValue, bool) {
	data, ok := readRequestBody(w, r, operation)
	if !ok {
		return pyValue{}, false
	}
	if len(data) == 0 {
		return pyValue{kind: pyNull}, true
	}
	body, err := decodePython(data)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return pyValue{}, false
	}
	return body, true
}

func validateNovaBody(w http.ResponseWriter, body pyValue, rules schema) bool {
	if err := rules.validate(body); err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return false
	}
	return true
}

func (h handler) createFlavor(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "flavor")
	if !ok || !validateNovaBody(w, body, flavorCreateSchema(scope.version)) {
		return
	}
	if !h.authorize(w, scope, "os_compute_api:os-flavor-manage:create", policy.Target{}) {
		return
	}
	spec, err := parseFlavorCreate(body.fields["flavor"], scope.version)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	flavor, err := h.service.CreateFlavor(spec)
	if err != nil {
		writeFlavorError(w, err)
		return
	}
	h.writeFlavor(w, r, scope, flavor)
}

func parseFlavorCreate(fields pyValue, version microversion) (appcompute.FlavorCreate, error) {
	name := fields.fields["name"].text
	spec := appcompute.FlavorCreate{
		Name:       strings.TrimFunc(name, unicode.IsSpace),
		RxTxFactor: 1,
		Public:     true,
	}
	if id, ok := fields.field("id"); ok && id.kind != pyNull && !(id.isNumber() && id.number == 0) {
		spec.ID = id.str()
	}
	integers := []struct {
		field, name string
		target      *int
		minimum     int
	}{
		{"ram", "ram", &spec.RAMMiB, 1},
		{"vcpus", "vcpus", &spec.VCPUs, 1},
		{"disk", "disk", &spec.DiskGiB, 0},
		{"OS-FLV-EXT-DATA:ephemeral", "ephemeral", &spec.EphemeralGiB, 0},
		{"swap", "swap", &spec.SwapMiB, 0},
	}
	for _, item := range integers {
		value, ok := fields.field(item.field)
		if !ok {
			continue
		}
		number, err := strconv.Atoi(strings.TrimFunc(value.str(), unicode.IsSpace))
		if err != nil {
			return appcompute.FlavorCreate{}, errors.New("Invalid input received: " + item.name + " must be an integer")
		}
		*item.target = number
	}
	if value, ok := fields.field("rxtx_factor"); ok {
		number := value.number
		if value.kind == pyString {
			number, _ = strconv.ParseFloat(strings.TrimSpace(value.text), 64)
		}
		if !(number > 0) || number > maxFlavorRxTxFactor {
			return appcompute.FlavorCreate{}, errors.New(
				"Invalid input received: 'rxtx_factor' argument must be a float between 0 and 3.40282e+38")
		}
		spec.RxTxFactor = number
	}
	if value, ok := fields.field("os-flavor-access:is_public"); ok {
		spec.Public = value.flag || (value.kind == pyString && pythonTrue(value.text))
	}
	if version.atLeast(55) {
		if value, ok := fields.field("description"); ok && value.kind == pyString {
			description := value.text
			spec.Description = &description
		}
	}
	return spec, nil
}

func pythonTrue(text string) bool {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "1", "t", "true", "on", "y", "yes":
		return true
	}
	return false
}

func (h handler) updateFlavor(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !scope.version.atLeast(55) {
		writeFault(w, http.StatusNotFound, "itemNotFound", "The resource could not be found.")
		return
	}
	body, ok := readNovaBody(w, r, "flavor")
	if !ok || !validateNovaBody(w, body, flavorUpdateSchema) {
		return
	}
	if !h.authorize(w, scope, "os_compute_api:os-flavor-manage:update", policy.Target{}) {
		return
	}
	var description *string
	if value := body.fields["flavor"].fields["description"]; value.kind == pyString {
		description = &value.text
	}
	flavor, err := h.service.UpdateFlavorDescription(scope.flavorAccess(), pathParam(r, "flavorID"), description)
	if err != nil {
		writeFlavorError(w, err)
		return
	}
	h.writeFlavor(w, r, scope, flavor)
}

func (h handler) deleteFlavor(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !h.authorize(w, scope, "os_compute_api:os-flavor-manage:delete", policy.Target{}) {
		return
	}
	if err := h.service.DeleteFlavor(pathParam(r, "flavorID")); err != nil {
		writeFlavorError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeEmpty(w, http.StatusAccepted)
}
