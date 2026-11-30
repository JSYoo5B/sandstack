package identity

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type projectBody struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	DomainID    string         `json:"domain_id"`
	Description string         `json:"description"`
	Enabled     bool           `json:"enabled"`
	ParentID    string         `json:"parent_id"`
	IsDomain    bool           `json:"is_domain"`
	Tags        []string       `json:"tags"`
	Options     map[string]any `json:"options"`
	Links       projectLinks   `json:"links"`
}

type projectLinks struct {
	Self string `json:"self"`
}

type projectListLinks struct {
	Self     string  `json:"self"`
	Previous *string `json:"previous"`
	Next     *string `json:"next"`
}

type projectList struct {
	Projects []projectBody    `json:"projects"`
	Links    projectListLinks `json:"links"`
}

func (h handler) listTokenProjects(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	projects, err := h.service.ListTokenProjects(token)
	if err != nil {
		h.writeProjectError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, h.projectList(r, projects))
}

func (h handler) listUserProjects(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	projects, err := h.service.ListUserProjects(token, chi.URLParam(r, "userID"), appidentity.ProjectFilter{
		DomainIDs: query["domain_id"],
		Enabled:   query["enabled"],
		Names:     query["name"],
	})
	if err != nil {
		h.writeProjectError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, h.projectList(r, projects))
}

func (h handler) writeProjectError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, appidentity.ErrInvalidToken):
		h.writeError(w, r, http.StatusUnauthorized, "A valid authentication token is required.")
	case errors.Is(err, appidentity.ErrForbidden):
		h.writeError(w, r, http.StatusForbidden,
			"You are not authorized to perform the requested action: identity:list_user_projects.")
	default:
		h.writeError(w, r, http.StatusInternalServerError, "Unable to list projects.")
	}
}

func (h handler) projectList(r *http.Request, projects []domainidentity.Project) projectList {
	bodies := make([]projectBody, 0, len(projects))
	for _, project := range projects {
		bodies = append(bodies, projectBody{
			ID:       project.ID,
			Name:     project.Name,
			DomainID: project.Domain.ID,
			Enabled:  true,
			ParentID: project.Domain.ID,
			Tags:     []string{},
			Options:  map[string]any{},
			Links:    projectLinks{Self: h.endpointURL(r, identityPath+"/projects/"+project.ID)},
		})
	}
	self := h.endpointURL(r, r.URL.Path)
	if r.URL.RawQuery != "" {
		self += "?" + r.URL.RawQuery
	}
	return projectList{Projects: bodies, Links: projectListLinks{Self: self}}
}
