package identity

import (
	"net/http"
	"net/url"
	"strconv"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/go-chi/chi/v5"
)

const limitsPath = identityPath + "/limits"

type limitBody struct {
	ID            string       `json:"id"`
	ServiceID     string       `json:"service_id"`
	RegionID      *string      `json:"region_id"`
	ResourceName  string       `json:"resource_name"`
	ProjectID     *string      `json:"project_id"`
	DomainID      *string      `json:"domain_id"`
	ResourceLimit int64        `json:"resource_limit"`
	Description   *string      `json:"description"`
	Links         projectLinks `json:"links"`
}

type embeddedLimit struct {
	ID            string  `json:"id"`
	ServiceID     string  `json:"service_id"`
	RegionID      *string `json:"region_id"`
	ResourceName  string  `json:"resource_name"`
	ProjectID     *string `json:"project_id"`
	DomainID      *string `json:"domain_id"`
	ResourceLimit int64   `json:"resource_limit"`
	Description   *string `json:"description"`
}

func registerLimits(router chi.Router, h handler) {
	getAndHead(router, limitsPath, h.listLimits)
	router.Post(limitsPath, h.createLimits)
	getAndHead(router, limitsPath+"/model", h.getLimitModel)
	memberPath := limitsPath + "/{limitID}"
	getAndHead(router, memberPath, h.getLimit)
	router.Patch(memberPath, h.updateLimit)
	router.Delete(memberPath, h.deleteLimit)
}

func (h handler) listLimits(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	if detail, valid := limitQuerySchema.validate(firstValues(query)); !valid {
		h.writeError(w, r, http.StatusBadRequest, detail)
		return
	}
	limit := registeredLimitRequestLimit(query)
	page, err := h.service.ListLimitsPage(token,
		appidentity.NewListFilters(query, appidentity.LimitListFilters...), limit)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_limits", "Unable to list limits.")
		return
	}
	h.writeLimitCollection(w, r, http.StatusOK, page.Limits, true, page.Truncated, limit)
}

func (h handler) createLimits(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, limitsCreateSchema)
	if !ok {
		return
	}
	items := body["limits"].([]any)
	requests := make([]map[string]any, len(items))
	for i, item := range items {
		requests[i] = item.(map[string]any)
	}
	records, err := h.service.CreateLimits(token, requests)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:create_limits", "Unable to create limits.")
		return
	}
	h.writeLimitCollection(w, r, http.StatusCreated, records, false, false, nil)
}

func (h handler) getLimit(w http.ResponseWriter, r *http.Request) {
	record, err := h.service.GetLimit(authToken(r), pathParam(r, "limitID"))
	h.writeLimit(w, r, record, err, "identity:get_limit")
}

func (h handler) updateLimit(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, limitUpdateSchema)
	if !ok {
		return
	}
	record, err := h.service.UpdateLimit(token, pathParam(r, "limitID"), member(body, "limit"))
	h.writeLimit(w, r, record, err, "identity:update_limit")
}

func (h handler) deleteLimit(w http.ResponseWriter, r *http.Request) {
	err := h.service.DeleteLimit(authToken(r), pathParam(r, "limitID"))
	h.writeNoContent(w, r, err, "identity:delete_limit")
}

func (h handler) getLimitModel(w http.ResponseWriter, r *http.Request) {
	model, err := h.service.GetLimitModel(authToken(r))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:get_limit_model", "Unable to read the limit model.")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"model": map[string]string{
		"name": model.Name, "description": model.Description,
	}})
}

func (h handler) limitBody(r *http.Request, record domainidentity.Limit) limitBody {
	return limitBody{
		ID: record.ID, ServiceID: record.ServiceID, RegionID: record.RegionID,
		ResourceName: record.ResourceName, ProjectID: record.ProjectID, DomainID: record.DomainID,
		ResourceLimit: record.ResourceLimit, Description: record.Description,
		Links: projectLinks{Self: h.endpointURL(r, limitsPath+"/"+record.ID)},
	}
}

// Limits embedded in a project carry no links.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/core.py#L639-L649
func embeddedLimits(records []domainidentity.Limit) []embeddedLimit {
	limits := make([]embeddedLimit, 0, len(records))
	for _, record := range records {
		limits = append(limits, embeddedLimit{
			ID: record.ID, ServiceID: record.ServiceID, RegionID: record.RegionID,
			ResourceName: record.ResourceName, ProjectID: record.ProjectID, DomainID: record.DomainID,
			ResourceLimit: record.ResourceLimit, Description: record.Description,
		})
	}
	return limits
}

func (h handler) writeLimit(w http.ResponseWriter, r *http.Request, record domainidentity.Limit, err error, action string) {
	if err != nil {
		h.writeServiceError(w, r, err, action, "Unable to manage the limit.")
		return
	}
	writeJSON(w, r, http.StatusOK, struct {
		Limit limitBody `json:"limit"`
	}{h.limitBody(r, record)})
}

func (h handler) writeLimitCollection(w http.ResponseWriter, r *http.Request, status int, records []domainidentity.Limit, includeLinks, truncated bool, limit *int) {
	bodies := make([]limitBody, 0, len(records))
	for _, record := range records {
		bodies = append(bodies, h.limitBody(r, record))
	}
	body := map[string]any{"limits": bodies}
	if includeLinks {
		lastID := ""
		if len(records) > 0 {
			lastID = records[len(records)-1].ID
		}
		body["links"] = h.limitCollectionLinks(r, truncated, lastID, limit)
	}
	if truncated {
		body["truncated"] = true
	}
	writeJSON(w, r, status, body)
}

func (h handler) limitCollectionLinks(r *http.Request, truncated bool, lastID string, limit *int) projectListLinks {
	links := projectListLinks{Self: h.requestURL(r)}
	if truncated && lastID != "" && limit != nil {
		query := make(url.Values)
		for key, values := range r.URL.Query() {
			if len(values) > 0 {
				query.Set(key, values[0])
			}
		}
		query.Set("marker", lastID)
		query.Set("limit", strconv.Itoa(*limit))
		next := h.endpointURL(r, r.URL.Path) + "?" + query.Encode()
		links.Next = &next
	}
	return links
}
