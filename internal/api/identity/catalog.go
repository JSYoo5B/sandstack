package identity

import (
	"errors"
	"net/http"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

type catalogService struct {
	ID        string            `json:"id"`
	Type      string            `json:"type"`
	Name      string            `json:"name"`
	Endpoints []catalogEndpoint `json:"endpoints"`
}

type catalogEndpoint struct {
	ID        string `json:"id"`
	Interface string `json:"interface"`
	Region    string `json:"region"`
	RegionID  string `json:"region_id"`
	URL       string `json:"url"`
}

type catalogResponse struct {
	Catalog []catalogService `json:"catalog"`
	Links   catalogLinks     `json:"links"`
}

type catalogLinks struct {
	Self string `json:"self"`
}

func (h handler) catalog(r *http.Request, projectID string) []catalogService {
	entries := h.service.Catalog()
	services := make([]catalogService, 0, len(entries))
	for _, entry := range entries {
		service := catalogService{
			ID: entry.ServiceID, Type: entry.Type, Name: entry.Name, Endpoints: []catalogEndpoint{},
		}
		path := entry.Path
		if entry.ProjectScoped {
			path += "/" + projectID
		}
		if !entry.ProjectScoped || projectID != "" {
			service.Endpoints = append(service.Endpoints, catalogEndpoint{
				ID:        entry.EndpointID,
				Interface: "public",
				Region:    entry.RegionID,
				RegionID:  entry.RegionID,
				URL:       h.endpointURL(r, path),
			})
		}
		services = append(services, service)
	}
	return services
}

func (h handler) getCatalog(w http.ResponseWriter, r *http.Request) {
	tokens := r.Header.Values("X-Auth-Token")
	if len(tokens) != 1 || tokens[0] == "" {
		h.writeError(w, r, http.StatusUnauthorized, unauthorizedMessage)
		return
	}
	projectID, err := h.service.ProjectForToken(tokens[0])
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
		Catalog: h.catalog(r, projectID),
		Links:   catalogLinks{Self: h.endpointURL(r, identityPath+"/auth/catalog")},
	})
}
