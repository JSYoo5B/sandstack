package identity

import (
	"errors"
	"net/http"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type catalogService struct {
	ID        string           `json:"id"`
	Type      string           `json:"type"`
	Name      string           `json:"name"`
	Endpoints []map[string]any `json:"endpoints"`
}

type catalogResponse struct {
	Catalog []catalogService `json:"catalog"`
	Links   catalogLinks     `json:"links"`
}

type catalogLinks struct {
	Self string `json:"self"`
}

func (h handler) catalog(r *http.Request, catalog []domainidentity.CatalogService) []catalogService {
	services := make([]catalogService, 0, len(catalog))
	for _, entry := range catalog {
		service := catalogService{
			ID: entry.ID, Type: entry.Type, Name: entry.Name, Endpoints: make([]map[string]any, 0, len(entry.Endpoints)),
		}
		for _, endpoint := range entry.Endpoints {
			body := attributesOf(endpoint.Extra)
			body["id"] = endpoint.ID
			body["interface"] = endpoint.Interface
			body["region_id"] = nilIfBlank(endpoint.RegionID)
			body["region"] = nilIfBlank(endpoint.RegionID)
			body["url"] = h.endpointLocation(r, endpoint)
			service.Endpoints = append(service.Endpoints, body)
		}
		services = append(services, service)
	}
	return services
}

func attributesOf(values domainidentity.Attributes) map[string]any {
	body := map[string]any(values.Clone())
	if body == nil {
		body = map[string]any{}
	}
	return body
}

func nilIfBlank(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func (h handler) getCatalog(w http.ResponseWriter, r *http.Request) {
	tokens := r.Header.Values("X-Auth-Token")
	if len(tokens) != 1 || tokens[0] == "" {
		h.writeError(w, r, http.StatusUnauthorized, unauthorizedMessage)
		return
	}
	catalog, err := h.service.TokenCatalog(tokens[0])
	if err != nil {
		if errors.Is(err, appidentity.ErrProjectScopeRequired) {
			h.writeError(w, r, http.StatusForbidden, "You are not authorized to perform the requested action.")
			return
		}
		if errors.Is(err, appidentity.ErrInvalidToken) {
			h.writeError(w, r, http.StatusUnauthorized, unauthorizedMessage)
			return
		}
		h.writeError(w, r, http.StatusInternalServerError, "Unable to validate the authentication token.")
		return
	}

	writeJSON(w, r, http.StatusOK, catalogResponse{
		Catalog: h.catalog(r, catalog),
		Links:   catalogLinks{Self: h.endpointURL(r, identityPath+"/auth/catalog")},
	})
}
