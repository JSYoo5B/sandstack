package identity

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/go-chi/chi/v5"
)

const registeredLimitsPath = identityPath + "/registered_limits"

type registeredLimitBody struct {
	ID           string       `json:"id"`
	ServiceID    string       `json:"service_id"`
	RegionID     *string      `json:"region_id"`
	ResourceName string       `json:"resource_name"`
	DefaultLimit int64        `json:"default_limit"`
	Description  *string      `json:"description"`
	Links        projectLinks `json:"links"`
}

func registerRegisteredLimits(router chi.Router, h handler) {
	getAndHead(router, registeredLimitsPath, h.listRegisteredLimits)
	router.Post(registeredLimitsPath, h.createRegisteredLimits)
	memberPath := registeredLimitsPath + "/{registeredLimitID}"
	getAndHead(router, memberPath, h.getRegisteredLimit)
	router.Patch(memberPath, h.updateRegisteredLimit)
	router.Delete(memberPath, h.deleteRegisteredLimit)
}

func (h handler) listRegisteredLimits(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	if detail, valid := registeredLimitQuerySchema.validate(firstValues(query)); !valid {
		h.writeError(w, r, http.StatusBadRequest, detail)
		return
	}
	limit := registeredLimitRequestLimit(query)
	page, err := h.service.ListRegisteredLimitsPage(token,
		appidentity.NewListFilters(query, appidentity.RegisteredLimitListFilters...), limit)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_registered_limits", "Unable to list registered limits.")
		return
	}
	h.writeRegisteredLimitCollection(w, r, http.StatusOK, page.RegisteredLimits, true, page.Truncated, limit)
}

func (h handler) createRegisteredLimits(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, registeredLimitsCreateSchema)
	if !ok {
		return
	}
	items := body["registered_limits"].([]any)
	requests := make([]map[string]any, len(items))
	for i, item := range items {
		requests[i] = item.(map[string]any)
	}
	records, err := h.service.CreateRegisteredLimits(token, requests)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:create_registered_limits", "Unable to create registered limits.")
		return
	}
	h.writeRegisteredLimitCollection(w, r, http.StatusCreated, records, false, false, nil)
}

func (h handler) getRegisteredLimit(w http.ResponseWriter, r *http.Request) {
	record, err := h.service.GetRegisteredLimit(authToken(r), pathParam(r, "registeredLimitID"))
	h.writeRegisteredLimit(w, r, record, err, "identity:get_registered_limit")
}

func (h handler) updateRegisteredLimit(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, registeredLimitUpdateSchema)
	if !ok {
		return
	}
	record, err := h.service.UpdateRegisteredLimit(token, pathParam(r, "registeredLimitID"), member(body, "registered_limit"))
	h.writeRegisteredLimit(w, r, record, err, "identity:update_registered_limit")
}

func (h handler) deleteRegisteredLimit(w http.ResponseWriter, r *http.Request) {
	err := h.service.DeleteRegisteredLimit(authToken(r), pathParam(r, "registeredLimitID"))
	h.writeNoContent(w, r, err, "identity:delete_registered_limit")
}

func (h handler) registeredLimitBody(r *http.Request, record domainidentity.RegisteredLimit) registeredLimitBody {
	return registeredLimitBody{
		ID: record.ID, ServiceID: record.ServiceID, RegionID: record.RegionID, ResourceName: record.ResourceName,
		DefaultLimit: record.DefaultLimit, Description: record.Description,
		Links: projectLinks{Self: h.endpointURL(r, registeredLimitsPath+"/"+record.ID)},
	}
}

func (h handler) writeRegisteredLimit(w http.ResponseWriter, r *http.Request, record domainidentity.RegisteredLimit, err error, action string) {
	if err != nil {
		h.writeServiceError(w, r, err, action, "Unable to manage the registered limit.")
		return
	}
	writeJSON(w, r, http.StatusOK, struct {
		RegisteredLimit registeredLimitBody `json:"registered_limit"`
	}{h.registeredLimitBody(r, record)})
}

func (h handler) writeRegisteredLimitCollection(w http.ResponseWriter, r *http.Request, status int, records []domainidentity.RegisteredLimit, includeLinks bool, truncated bool, limit *int) {
	bodies := make([]registeredLimitBody, 0, len(records))
	for _, record := range records {
		bodies = append(bodies, h.registeredLimitBody(r, record))
	}
	body := map[string]any{"registered_limits": bodies}
	if includeLinks {
		links := projectListLinks{Self: h.requestURL(r)}
		if truncated && len(records) > 0 {
			query := make(url.Values)
			for key, values := range r.URL.Query() {
				if len(values) > 0 {
					query.Set(key, values[0])
				}
			}
			query.Set("marker", records[len(records)-1].ID)
			query.Set("limit", strconv.Itoa(*limit))
			next := h.endpointURL(r, r.URL.Path) + "?" + query.Encode()
			links.Next = &next
		}
		body["links"] = links
	}
	if truncated {
		body["truncated"] = true
	}
	writeJSON(w, r, status, body)
}

// The pinned API reads the first limit, caps Python integers, and surfaces invalid
// integer conversion as an unexpected error after policy enforcement. Negative
// values are a documented local unsupported bound and share that error path.
func registeredLimitRequestLimit(query url.Values) *int {
	value := query.Get("limit")
	if value == "" {
		return nil
	}
	canonical, valid := integers.Parse(value)
	if !valid || strings.HasPrefix(canonical, "-") {
		invalid := -1
		return &invalid
	}
	if len(canonical) > 4 || (len(canonical) == 4 && canonical > "1000") {
		capped := 1000
		return &capped
	}
	limit, _ := strconv.Atoi(canonical)
	return &limit
}
