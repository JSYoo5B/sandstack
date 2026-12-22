package volume

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

const (
	quotaSetsPath     = projectPath + "/os-quota-sets"
	quotaSetPath      = quotaSetsPath + "/{quotaProjectID}"
	quotaShowPolicy   = "volume_extension:quotas:show"
	quotaUpdatePolicy = "volume_extension:quotas:update"
	quotaDeletePolicy = "volume_extension:quotas:delete"
	maxQuotaValue     = 2147483647
)

var nonQuotaKeys = []string{"tenant_id", "id"}

func (h handler) registerQuotaRoutes(router chi.Router) {
	router.Get(quotaSetPath, h.withProject(h.showQuotaSet))
	router.Get(quotaSetPath+"/defaults", h.withProject(h.showQuotaDefaults))
	router.Put(quotaSetPath, h.withProject(h.updateQuotaSet))
	router.Delete(quotaSetPath, h.withProject(h.deleteQuotaSet))
}

func (h handler) showQuotaSet(w http.ResponseWriter, r *http.Request, projectID string) {
	target := pathParam(r, "quotaProjectID")
	if !h.authorize(w, r, target, quotaShowPolicy) {
		return
	}
	query, _ := url.ParseQuery(r.URL.RawQuery)
	usage := false
	if _, requested := query["usage"]; requested {
		var ok bool
		if usage, ok = queryBool(w, query, "usage"); !ok {
			return
		}
	}
	items := h.service.Quotas(target)
	writeQuotaSet(w, &target, items, usage)
}

func (h handler) showQuotaDefaults(w http.ResponseWriter, r *http.Request, _ string) {
	target := pathParam(r, "quotaProjectID")
	if !h.authorize(w, r, target, quotaShowPolicy) {
		return
	}
	writeQuotaSet(w, &target, h.service.QuotaDefaults(), false)
}

func (h handler) updateQuotaSet(w http.ResponseWriter, r *http.Request, _ string) {
	target := pathParam(r, "quotaProjectID")
	body, ok := readSchemaBody(w, r)
	if !ok {
		return
	}
	if hasNonObjectQuotaSet(body) {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return
	}
	if !h.validateQuotaBody(w, body) || !h.authorize(w, r, target, quotaUpdatePolicy) {
		return
	}
	if length := utf8.RuneCountInString(target); length > maxVolumeTextLength {
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid input received: quota_set_name has "+
			strconv.Itoa(length)+" characters, more than "+strconv.Itoa(maxVolumeTextLength)+".")
		return
	}
	value, _ := decodeValidJSON(bytes.TrimSpace(body))
	set := value.fields["quota_set"]
	var changes []app.QuotaChange
	for _, key := range set.keys {
		if slices.Contains(nonQuotaKeys, key) {
			continue
		}
		field := set.fields[key]
		text := string(field.raw)
		if field.kind == kindString {
			text = field.text
		}
		canonical, _ := integers.Parse(text)
		limit, _ := strconv.Atoi(canonical)
		changes = append(changes, app.QuotaChange{Resource: key, Limit: limit, Text: field.kind == kindString})
	}
	err := h.service.UpdateQuotas(target, changes)
	var below app.QuotaBelowUsageError
	switch {
	case errors.As(err, &below):
		writeFault(w, http.StatusBadRequest, "badRequest", below.Error())
	case errors.Is(err, app.ErrQuotaValueNotComparable):
		writeFault(w, http.StatusBadRequest, "badRequest", malformedRequestMessage)
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	default:
		writeQuotaSet(w, nil, h.service.Quotas(target), false)
	}
}

func (h handler) deleteQuotaSet(w http.ResponseWriter, r *http.Request, _ string) {
	target := pathParam(r, "quotaProjectID")
	if !h.authorize(w, r, target, quotaDeletePolicy) {
		return
	}
	h.service.DeleteQuotas(target)
	writeEmptyJSON(w, http.StatusOK)
}

// hasNonObjectQuotaSet reports a body whose quota_set crashes Cinder's
// format checker, which reads it as an object whatever its type is.
func hasNonObjectQuotaSet(body json.RawMessage) bool {
	value, ok := decodeValidJSON(bytes.TrimSpace(body))
	if !ok || value.kind != kindObject {
		return false
	}
	set, present := value.fields["quota_set"]
	return present && set.kind != kindObject
}

func (h handler) validateQuotaBody(w http.ResponseWriter, body json.RawMessage) bool {
	resources := h.service.QuotaResourceNames()
	return validateBody(w, body, schemaOf(
		typeIs("object"),
		properties(property("quota_set", schemaOf(
			typeIs("object"), minProperties(1), formatIs("quota_set", quotaSetFormat(resources)),
		))),
		required("quota_set"),
		noAdditionalProperties([]string{"quota_set"}),
	))
}

func writeQuotaSet(w http.ResponseWriter, projectID *string, items []app.QuotaItem, usage bool) {
	var body bytes.Buffer
	body.WriteString(`{"quota_set":{`)
	for _, item := range items {
		key, _ := json.Marshal(item.Resource)
		body.Write(key)
		body.WriteByte(':')
		if usage {
			body.WriteString(`{"limit":` + strconv.Itoa(item.Limit) + `,"in_use":` + strconv.Itoa(item.InUse) +
				`,"reserved":` + strconv.Itoa(item.Reserved) + `}`)
		} else {
			body.WriteString(strconv.Itoa(item.Limit))
		}
		body.WriteByte(',')
	}
	if projectID != nil {
		id, _ := json.Marshal(*projectID)
		body.WriteString(`"id":`)
		body.Write(id)
	} else {
		body.Truncate(body.Len() - 1)
	}
	body.WriteString("}}")
	writeJSON(w, http.StatusOK, json.RawMessage(body.Bytes()))
}

func quotaSetFormat(resources []string) formatCheck {
	return func(node schemaNode) (bool, *schemaFault) {
		return checkQuotaSetFormat(node, resources)
	}
}

func checkQuotaSetFormat(node schemaNode, resources []string) (bool, *schemaFault) {
	if node.value.kind != kindObject {
		return true, nil
	}
	var badKeys []string
	for _, key := range node.value.keys {
		if slices.Contains(nonQuotaKeys, key) {
			continue
		}
		if !slices.Contains(resources, key) {
			badKeys = append(badKeys, key)
			continue
		}
		if message := quotaValueError(key, node.value.fields[key]); message != "" {
			return false, directFault(message)
		}
	}
	if len(badKeys) > 0 {
		return false, directFault("Invalid input received: Bad key(s) in quota set: " + strings.Join(badKeys, ", "))
	}
	return true, nil
}

func quotaValueError(key string, value *jsonValue) string {
	var text string
	switch {
	case value.kind == kindString:
		text = value.text
	case value.isType("integer"):
		text = string(value.raw)
	default:
		return key + " must be an integer"
	}
	canonical, valid := integers.Parse(text)
	if !valid {
		return key + " must be an integer"
	}
	number, err := strconv.ParseInt(canonical, 10, 64)
	switch {
	case strings.HasPrefix(canonical, "-") && (err != nil || number < -1):
		return key + " must be >= -1"
	case err != nil || number > maxQuotaValue:
		return key + " must be <= " + strconv.Itoa(maxQuotaValue)
	}
	return ""
}
