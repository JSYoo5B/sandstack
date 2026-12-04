package identity

import (
	"errors"
	"net/http"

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

type projectResponse struct {
	Project projectBody `json:"project"`
}

func (h handler) listTokenProjects(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	projects, err := h.service.ListTokenProjects(token)
	if err != nil {
		h.writeReadError(w, r, err, "identity:get_auth_projects", "Unable to list projects.")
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
	projects, err := h.service.ListUserProjects(token, pathParam(r, "userID"), appidentity.ProjectFilter{
		DomainIDs: query["domain_id"],
		Enabled:   query["enabled"],
		Names:     query["name"],
	})
	if err != nil {
		h.writeReadError(w, r, err, "identity:list_user_projects", "Unable to list projects.")
		return
	}
	writeJSON(w, r, http.StatusOK, h.projectList(r, projects))
}

func (h handler) getProject(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	project, err := h.service.GetProject(token, pathParam(r, "projectID"))
	if err != nil {
		h.writeReadError(w, r, err, "identity:get_project", "Unable to get the project.")
		return
	}
	writeJSON(w, r, http.StatusOK, projectResponse{Project: h.projectBody(r, project)})
}

func (h handler) listProjectTags(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	tags, err := h.service.ListProjectTags(token, pathParam(r, "projectID"))
	if err != nil {
		h.writeReadError(w, r, err, "identity:list_project_tags", "Unable to list project tags.")
		return
	}
	writeJSON(w, r, http.StatusOK, struct {
		Links projectLinks `json:"links"`
		Tags  []string     `json:"tags"`
	}{Links: projectLinks{Self: h.endpointURL(r, identityPath)}, Tags: tags})
}

func (h handler) writeReadError(w http.ResponseWriter, r *http.Request, err error, action, failure string) {
	switch {
	case errors.Is(err, appidentity.ErrInvalidToken):
		h.writeError(w, r, http.StatusUnauthorized, unauthorizedMessage)
	case errors.Is(err, appidentity.ErrForbidden):
		h.writeError(w, r, http.StatusForbidden,
			"You are not authorized to perform the requested action: "+action+".")
	default:
		h.writeError(w, r, http.StatusInternalServerError, failure)
	}
}

func (h handler) projectBody(r *http.Request, project domainidentity.Project) projectBody {
	return projectBody{
		ID:       project.ID,
		Name:     project.Name,
		DomainID: project.Domain.ID,
		Enabled:  true,
		ParentID: project.Domain.ID,
		Tags:     []string{},
		Options:  map[string]any{},
		Links:    projectLinks{Self: h.endpointURL(r, identityPath+"/projects/"+project.ID)},
	}
}

func (h handler) projectList(r *http.Request, projects []domainidentity.Project) projectList {
	bodies := make([]projectBody, 0, len(projects))
	for _, project := range projects {
		bodies = append(bodies, h.projectBody(r, project))
	}
	return projectList{Projects: bodies, Links: projectListLinks{Self: h.requestURL(r)}}
}

func (h handler) requestURL(r *http.Request) string {
	self := h.endpointURL(r, r.URL.Path)
	if r.URL.RawQuery != "" {
		self += "?" + r.URL.RawQuery
	}
	return self
}
