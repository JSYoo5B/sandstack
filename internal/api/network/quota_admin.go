package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"unicode"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

type quotaListEntry struct {
	quotaBody
	ProjectID string `json:"project_id"`
	TenantID  string `json:"tenant_id"`
}

type quotaRequestError struct {
	kind    string
	message string
}

func (e quotaRequestError) Error() string {
	return e.message
}

func badQuotaRequest(message string) quotaRequestError {
	return quotaRequestError{kind: "HTTPBadRequest", message: message}
}

func (h handler) listQuotas(w http.ResponseWriter, r *http.Request, projectID string) {
	caller := h.policyCaller(r)
	if !caller.allowed("get_quota", policy.Target{"project_id": projectID, "tenant_id": projectID}) {
		writeQuotaPolicyRefusal(w, "get_quota")
		return
	}
	entries := []quotaListEntry{}
	for _, quota := range h.service.ListProjectQuotas() {
		if !caller.allowed("get_quota", policy.Target{"project_id": quota.ProjectID, "tenant_id": quota.ProjectID}) {
			continue
		}
		entries = append(entries, quotaListEntry{
			quotaBody: quotaBody(quota.Limits), ProjectID: quota.ProjectID, TenantID: quota.ProjectID,
		})
	}
	writeJSON(w, http.StatusOK, struct {
		Quotas []quotaListEntry `json:"quotas"`
	}{Quotas: entries})
}

func (h handler) updateQuota(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.policyCaller(r).allowed("update_quota", policy.Target{"project_id": projectID, "tenant_id": projectID}) {
		writeQuotaPolicyRefusal(w, "update_quota")
		return
	}
	data, ok := readCreateBody(w, r, "quota")
	if !ok {
		return
	}
	if quotaBodyUnnamed(data) {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
		return
	}
	limits, force, err := parseQuotaUpdate(data)
	var requestErr quotaRequestError
	if errors.As(err, &requestErr) {
		writeError(w, http.StatusBadRequest, requestErr.kind, requestErr.message)
		return
	}
	quota, err := h.service.UpdateProjectQuota(pathParam(r, "quotaProjectID"), limits, force)
	var usageErr *app.QuotaBelowUsageError
	if errors.As(err, &usageErr) {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", usageErr.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to update the quota.")
		return
	}
	writeQuota(w, quota)
}

// Neutron's body hook skips a body that names no quota, which the controller
// then fails to read.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/controllers/quota.py#L105-L113
func quotaBodyUnnamed(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	var body map[string]json.RawMessage
	if json.Unmarshal(data, &body) != nil || body == nil {
		return false
	}
	_, single := body["quota"]
	_, bulk := body["quotas"]
	return !single && !bulk
}

func (h handler) deleteQuota(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.policyCaller(r).allowed("delete_quota", policy.Target{"project_id": projectID, "tenant_id": projectID}) {
		writeQuotaPolicyRefusal(w, "delete_quota")
		return
	}
	quotaProjectID := pathParam(r, "quotaProjectID")
	if errors.Is(h.service.DeleteProjectQuota(quotaProjectID), app.ErrProjectQuotaNotFound) {
		writeError(w, http.StatusNotFound, "ProjectQuotaNotFound",
			fmt.Sprintf("Quota for project %s could not be found.", quotaProjectID))
		return
	}
	writeNoContent(w)
}

func parseQuotaUpdate(data []byte) ([]app.QuotaLimit, bool, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, false, badQuotaRequest("Resource body required")
	}
	body, bodyKeys, err := readOrderedObject(data)
	if err != nil {
		return nil, false, badQuotaRequest("Body contains invalid data")
	}
	if slices.Contains(bodyKeys, "quotas") {
		return nil, false, badQuotaRequest("Bulk operation not supported")
	}
	raw, found := body["quota"]
	if !found || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, false, badQuotaRequest("Unable to find 'quota' in request body")
	}
	values, keys, err := readOrderedObject(raw)
	if err != nil {
		return nil, false, badQuotaRequest("Object 'quota' contains invalid data")
	}
	force := bytes.Equal(bytes.TrimSpace(values["force"]), []byte("true"))
	keys = slices.DeleteFunc(keys, func(key string) bool { return key == "force" || key == "check_limit" })
	if err := quotaProjectFields(values, &keys); err != nil {
		return nil, false, err
	}
	var unknown []string
	for _, key := range keys {
		if !slices.Contains(app.QuotaResources, key) {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) > 0 {
		return nil, false, badQuotaRequest(fmt.Sprintf("Unrecognized attribute(s) '%s'", strings.Join(unknown, ", ")))
	}
	converted := map[string]int{}
	for _, resource := range app.QuotaResources {
		if !slices.Contains(keys, resource) {
			continue
		}
		value, err := quotaLimitValue(resource, values[resource])
		if err != nil {
			return nil, false, err
		}
		converted[resource] = value
	}
	limits := make([]app.QuotaLimit, 0, len(keys))
	for _, key := range keys {
		limits = append(limits, app.QuotaLimit{Resource: key, Limit: converted[key]})
	}
	return limits, force, nil
}

func quotaProjectFields(values map[string]json.RawMessage, keys *[]string) error {
	projectID, hasProject := values["project_id"]
	tenantID, hasTenant := values["tenant_id"]
	switch {
	case hasTenant && !hasProject:
		*keys = append(*keys, "project_id")
	case hasProject && !hasTenant:
		*keys = append(*keys, "tenant_id")
	case hasProject && hasTenant && !jsonValuesEqual(projectID, tenantID):
		return badQuotaRequest("'project_id' and 'tenant_id' do not match")
	}
	return nil
}

func jsonValuesEqual(a, b json.RawMessage) bool {
	var left, right any
	return json.Unmarshal(a, &left) == nil && json.Unmarshal(b, &right) == nil &&
		fmt.Sprintf("%#v", left) == fmt.Sprintf("%#v", right)
}

func quotaLimitValue(resource string, raw json.RawMessage) (int, error) {
	value, ok := pythonInt(raw)
	if !ok {
		text := pythonText(raw)
		return 0, quotaRequestError{
			kind:    "InvalidInput",
			message: fmt.Sprintf("Invalid input for operation: '%s' is not an integer.", text),
		}
	}
	reason := ""
	switch {
	case value.Cmp(big.NewInt(-1)) < 0:
		reason = fmt.Sprintf("'%s' is too small - must be at least '-1'", value)
	case value.Cmp(big.NewInt(math.MaxInt32)) > 0:
		reason = fmt.Sprintf("'%s' is too large - must be no larger than '%d'", value, math.MaxInt32)
	default:
		return int(value.Int64()), nil
	}
	return 0, badQuotaRequest(fmt.Sprintf("Invalid input for %s. Reason: %s.", resource, reason))
}

func pythonInt(raw json.RawMessage) (*big.Int, bool) {
	trimmed := bytes.TrimSpace(raw)
	switch string(trimmed) {
	case "true":
		return big.NewInt(1), true
	case "false":
		return big.NewInt(0), true
	}
	var text string
	if json.Unmarshal(trimmed, &text) == nil && !bytes.Equal(trimmed, []byte("null")) {
		return pythonIntText(text)
	}
	var number json.Number
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	if decoder.Decode(&number) != nil {
		return nil, false
	}
	if value, ok := new(big.Int).SetString(number.String(), 10); ok {
		return value, true
	}
	float, _, err := big.ParseFloat(number.String(), 10, 64, big.ToZero)
	if err != nil || float.IsInf() {
		return nil, false
	}
	value, _ := float.Int(nil)
	return value, true
}

func pythonIntText(text string) (*big.Int, bool) {
	text = strings.TrimFunc(text, unicode.IsSpace)
	digits := strings.TrimLeft(text, "+-")
	if len(text)-len(digits) > 1 || digits == "" || digits[0] == '_' || digits[len(digits)-1] == '_' ||
		strings.Contains(digits, "__") {
		return nil, false
	}
	value, ok := new(big.Int).SetString(strings.ReplaceAll(text, "_", ""), 10)
	return value, ok
}

func readOrderedObject(data []byte) (map[string]json.RawMessage, []string, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return nil, nil, errInvalidObject
	}
	fields := map[string]json.RawMessage{}
	var keys []string
	for decoder.More() {
		keyToken, err := decoder.Token()
		key, ok := keyToken.(string)
		if err != nil || !ok {
			return nil, nil, errInvalidObject
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, nil, errInvalidObject
		}
		if _, exists := fields[key]; !exists {
			keys = append(keys, key)
		}
		fields[key] = value
	}
	if end, err := decoder.Token(); err != nil || end != json.Delim('}') {
		return nil, nil, errInvalidObject
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, nil, errInvalidObject
	}
	return fields, keys, nil
}
