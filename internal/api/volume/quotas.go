package volume

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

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

var quotaUpdateSchema = schemaOf(
	typeIs("object"),
	properties(property("quota_set", schemaOf(
		typeIs("object"), minProperties(1), formatIs("quota_set", checkQuotaSetFormat),
	))),
	required("quota_set"),
	noAdditionalProperties([]string{"quota_set"}),
)

func (h handler) registerQuotaRoutes(router chi.Router) {
	router.Get(quotaSetPath, h.withProject(h.showQuotaSet))
	router.Get(quotaSetPath+"/defaults", h.withProject(showQuotaDefaults))
	router.Put(quotaSetPath, h.withProject(refuseQuotaUpdate))
	router.Delete(quotaSetPath, h.withProject(refusePolicy(quotaDeletePolicy)))
}

func (h handler) showQuotaSet(w http.ResponseWriter, r *http.Request, projectID string) {
	target := pathParam(r, "quotaProjectID")
	if target != projectID {
		writePolicyRefusal(w, quotaShowPolicy)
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
	items := h.service.Quotas(projectID)
	writeQuotaSet(w, target, items, usage)
}

func showQuotaDefaults(w http.ResponseWriter, r *http.Request, projectID string) {
	target := pathParam(r, "quotaProjectID")
	if target != projectID {
		writePolicyRefusal(w, quotaShowPolicy)
		return
	}
	writeQuotaSet(w, target, app.QuotaDefaults(), false)
}

func refuseQuotaUpdate(w http.ResponseWriter, r *http.Request, _ string) {
	body, ok := readSchemaBody(w, r)
	if !ok || !validateBody(w, body, quotaUpdateSchema) {
		return
	}
	writePolicyRefusal(w, quotaUpdatePolicy)
}

func writeQuotaSet(w http.ResponseWriter, projectID string, items []app.QuotaItem, usage bool) {
	var body bytes.Buffer
	body.WriteString(`{"quota_set":{`)
	for _, item := range items {
		key, _ := json.Marshal(item.Resource)
		body.Write(key)
		body.WriteByte(':')
		if usage {
			body.WriteString(`{"limit":` + strconv.Itoa(item.Limit) + `,"in_use":` + strconv.Itoa(item.InUse) +
				`,"reserved":0}`)
		} else {
			body.WriteString(strconv.Itoa(item.Limit))
		}
		body.WriteByte(',')
	}
	id, _ := json.Marshal(projectID)
	body.WriteString(`"id":`)
	body.Write(id)
	body.WriteString("}}")
	writeJSON(w, http.StatusOK, json.RawMessage(body.Bytes()))
}

func checkQuotaSetFormat(node schemaNode) (bool, *schemaFault) {
	if node.value.kind != kindObject {
		return true, nil
	}
	resources := app.QuotaResourceNames()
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
