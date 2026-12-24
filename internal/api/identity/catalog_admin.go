package identity

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func registerCatalog(router chi.Router, h handler) {
	servicesPath := identityPath + "/services"
	servicePath := servicesPath + "/{serviceID}"
	getAndHead(router, servicesPath, h.listServices)
	router.Post(servicesPath, h.createService)
	getAndHead(router, servicePath, h.getService)
	router.Patch(servicePath, h.updateService)
	router.Delete(servicePath, h.deleteService)

	endpointsPath := identityPath + "/endpoints"
	endpointPath := endpointsPath + "/{endpointID}"
	getAndHead(router, endpointsPath, h.listEndpoints)
	router.Post(endpointsPath, h.createEndpoint)
	getAndHead(router, endpointPath, h.getEndpoint)
	router.Patch(endpointPath, h.updateEndpoint)
	router.Delete(endpointPath, h.deleteEndpoint)
}

func (h handler) listServices(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	services, page, err := h.service.ListServices(token,
		appidentity.NewListFilters(requestQuery(r), appidentity.ServiceListFilters...), requestQuery(r).Get("limit"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_services", "Unable to list services.")
		return
	}
	bodies := make([]map[string]any, 0, len(services))
	for _, service := range services {
		bodies = append(bodies, h.serviceBody(r, service))
	}
	writeJSON(w, r, http.StatusOK, struct {
		Services  []map[string]any `json:"services"`
		Links     projectListLinks `json:"links"`
		Truncated bool             `json:"truncated,omitempty"`
	}{
		Services: bodies, Truncated: page.Truncated,
		Links: h.pageLinks(r, lastID(services, func(record domainidentity.Service) string { return record.ID }), page),
	})
}

func (h handler) getService(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	service, err := h.service.GetService(token, pathParam(r, "serviceID"))
	h.writeService(w, r, http.StatusOK, service, err, "identity:get_service")
}

func (h handler) createService(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, serviceCreateSchema)
	if !ok {
		return
	}
	service, err := h.service.CreateService(token, member(body, "service"))
	h.writeService(w, r, http.StatusCreated, service, err, "identity:create_service")
}

func (h handler) updateService(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, serviceUpdateSchema)
	if !ok {
		return
	}
	service, err := h.service.UpdateService(token, pathParam(r, "serviceID"), member(body, "service"))
	h.writeService(w, r, http.StatusOK, service, err, "identity:update_service")
}

func (h handler) deleteService(w http.ResponseWriter, r *http.Request) {
	if err := h.service.DeleteService(authToken(r), pathParam(r, "serviceID")); err != nil {
		h.writeServiceError(w, r, err, "identity:delete_service", "Unable to delete the service.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) writeService(
	w http.ResponseWriter, r *http.Request, status int, service domainidentity.Service, err error, action string,
) {
	if err != nil {
		h.writeServiceError(w, r, err, action, "Unable to manage the service.")
		return
	}
	writeJSON(w, r, status, struct {
		Service map[string]any `json:"service"`
	}{Service: h.serviceBody(r, service)})
}

func (h handler) serviceBody(r *http.Request, service domainidentity.Service) map[string]any {
	body := appidentity.ServiceTarget(service)
	body["links"] = projectLinks{Self: h.endpointURL(r, identityPath+"/services/"+service.ID)}
	return body
}

func (h handler) listEndpoints(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	query := requestQuery(r)
	if detail, valid := endpointListQuerySchema.validate(firstValues(query)); !valid {
		h.writeError(w, r, http.StatusBadRequest, detail)
		return
	}
	endpoints, page, err := h.service.ListEndpoints(token,
		appidentity.NewListFilters(query, appidentity.EndpointListFilters...), query.Get("limit"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_endpoints", "Unable to list endpoints.")
		return
	}
	h.writeEndpointList(w, r, endpoints, true, page)
}

func (h handler) getEndpoint(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	endpoint, err := h.service.GetEndpoint(token, pathParam(r, "endpointID"))
	h.writeEndpoint(w, r, http.StatusOK, endpoint, err, "identity:get_endpoint")
}

func (h handler) createEndpoint(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, endpointCreateSchema)
	if !ok {
		return
	}
	endpoint, err := h.service.CreateEndpoint(token, member(body, "endpoint"))
	h.writeEndpoint(w, r, http.StatusCreated, endpoint, err, "identity:create_endpoint")
}

func (h handler) updateEndpoint(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, endpointUpdateSchema)
	if !ok {
		return
	}
	endpoint, err := h.service.UpdateEndpoint(token, pathParam(r, "endpointID"), member(body, "endpoint"))
	h.writeEndpoint(w, r, http.StatusOK, endpoint, err, "identity:update_endpoint")
}

func (h handler) deleteEndpoint(w http.ResponseWriter, r *http.Request) {
	if err := h.service.DeleteEndpoint(authToken(r), pathParam(r, "endpointID")); err != nil {
		h.writeServiceError(w, r, err, "identity:delete_endpoint", "Unable to delete the endpoint.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) writeEndpoint(
	w http.ResponseWriter, r *http.Request, status int, endpoint domainidentity.Endpoint, err error, action string,
) {
	if err != nil {
		h.writeServiceError(w, r, err, action, "Unable to manage the endpoint.")
		return
	}
	writeJSON(w, r, status, struct {
		Endpoint map[string]any `json:"endpoint"`
	}{Endpoint: h.endpointBody(r, endpoint, true)})
}

func (h handler) writeEndpointList(
	w http.ResponseWriter, r *http.Request, endpoints []domainidentity.Endpoint, withRegion bool,
	page appidentity.ListPage,
) {
	bodies := make([]map[string]any, 0, len(endpoints))
	for _, endpoint := range endpoints {
		bodies = append(bodies, h.endpointBody(r, endpoint, withRegion))
	}
	writeJSON(w, r, http.StatusOK, struct {
		Endpoints []map[string]any `json:"endpoints"`
		Links     projectListLinks `json:"links"`
		Truncated bool             `json:"truncated,omitempty"`
	}{
		Endpoints: bodies, Truncated: page.Truncated,
		Links: h.pageLinks(r, lastID(endpoints, func(record domainidentity.Endpoint) string { return record.ID }), page),
	})
}

func (h handler) endpointBody(r *http.Request, endpoint domainidentity.Endpoint, withRegion bool) map[string]any {
	body := appidentity.EndpointTarget(endpoint)
	body["url"] = h.endpointLocation(r, endpoint)
	if withRegion {
		body["region"] = body["region_id"]
	}
	body["links"] = projectLinks{Self: h.endpointURL(r, identityPath+"/endpoints/"+endpoint.ID)}
	return body
}

func (h handler) endpointLocation(r *http.Request, endpoint domainidentity.Endpoint) string {
	if endpoint.HostRelative {
		return strings.TrimSuffix(h.endpointURL(r, "/"), "/") + endpoint.URL
	}
	return endpoint.URL
}
