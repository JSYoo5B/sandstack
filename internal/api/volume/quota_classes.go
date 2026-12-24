package volume

import (
	"bytes"
	"math/big"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
)

const (
	quotaClassSetPath      = projectPath + "/os-quota-class-sets/{quotaClass}"
	quotaClassGetPolicy    = "volume_extension:quota_classes:get"
	quotaClassUpdatePolicy = "volume_extension:quota_classes:update"
	quotaClassKeySource    = `^[a-zA-Z0-9-_:. ]{1,300}$`
	quotaClassValueSource  = `^[0-9]*$`
	forbiddenMessage       = "Access was denied to this resource."
)

var (
	quotaClassKeyPattern   = regexp.MustCompile(`^[a-zA-Z0-9\-_:. ]{1,300}\n?$`)
	quotaClassValuePattern = regexp.MustCompile(`^[0-9]*\n?$`)
)

func (h handler) registerQuotaClassRoutes(router chi.Router) {
	router.Get(quotaClassSetPath, h.withProject(h.showQuotaClass))
	router.Put(quotaClassSetPath, h.withProject(h.updateQuotaClass))
}

func (h handler) showQuotaClass(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, quotaClassGetPolicy) {
		return
	}
	if !h.isAdmin(r) {
		writeFault(w, http.StatusForbidden, "forbidden", forbiddenMessage)
		return
	}
	class := pathParam(r, "quotaClass")
	h.writeQuotaClass(w, class, &class)
}

func (h handler) updateQuotaClass(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readSchemaBody(w, r)
	if !ok || !checkRequestSchema(w, body, quotaClassSchema(h.service.QuotaResourceNames())) ||
		!h.authorize(w, r, projectID, quotaClassUpdatePolicy) {
		return
	}
	class := pathParam(r, "quotaClass")
	if length := utf8.RuneCountInString(class); length > maxVolumeTextLength {
		writeFault(w, http.StatusBadRequest, "badRequest", "quota_class_name has "+
			strconv.Itoa(length)+" characters, more than "+strconv.Itoa(maxVolumeTextLength)+".")
		return
	}
	value, _ := decodeValidJSON(bytes.TrimSpace(body))
	set := value.fields["quota_class_set"]
	limits := make(map[string]int, len(set.keys))
	for _, key := range set.keys {
		field := set.fields[key]
		text := string(field.raw)
		if field.kind == kindString {
			text = field.text
		}
		limit, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil {
			writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
			return
		}
		limits[key] = limit
	}
	h.service.UpdateQuotaClass(class, limits)
	h.writeQuotaClass(w, class, nil)
}

func (h handler) writeQuotaClass(w http.ResponseWriter, class string, id *string) {
	body := map[string]any{}
	for _, item := range h.service.QuotaClass(class) {
		body[item.Resource] = item.Limit
	}
	if id != nil {
		body["id"] = *id
	}
	writeJSON(w, http.StatusOK, map[string]any{"quota_class_set": body})
}

func quotaClassSchema(resources []string) jsonSchema {
	value := schemaOf(
		typeIs("integer", "string"),
		matchesPattern(quotaClassValueSource, quotaClassValuePattern),
		integerWithin(-1, maxQuotaValue),
		minLength(1),
	)
	values := schemaPattern{text: quotaClassKeySource, pattern: quotaClassKeyPattern, schema: value}
	known := func(node schemaNode) (bool, *schemaFault) {
		if node.value.kind != kindObject {
			return true, nil
		}
		var badKeys []string
		for _, key := range node.value.keys {
			if !slices.Contains(resources, key) {
				badKeys = append(badKeys, key)
			}
		}
		if len(badKeys) > 0 {
			return false, directFault("Invalid input received: Bad key(s) in quota class set: " +
				strings.Join(badKeys, ", "))
		}
		return true, nil
	}
	set := schemaOf(
		typeIs("object"),
		formatIs("quota_class_set", known),
		patternProperties(values),
		noAdditionalProperties(nil, values),
	)
	return closedObject([]schemaProperty{property("quota_class_set", set)}, required("quota_class_set"))
}

func integerWithin(minimum, maximum int64) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		if !node.value.isType("integer") {
			return nil
		}
		number, ok := new(big.Int).SetString(string(node.value.raw), 10)
		switch {
		case !ok:
			return nil
		case number.Cmp(big.NewInt(minimum)) < 0:
			return node.fault(number.String() + " is less than the minimum of " + strconv.FormatInt(minimum, 10))
		case number.Cmp(big.NewInt(maximum)) > 0:
			return node.fault(number.String() + " is greater than the maximum of " + strconv.FormatInt(maximum, 10))
		}
		return nil
	}
}
