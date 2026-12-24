package identity

import (
	"net/http"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type projectLinks struct {
	Self string `json:"self"`
}

type projectListLinks struct {
	Self     string  `json:"self"`
	Previous *string `json:"previous"`
	Next     *string `json:"next"`
}

type projectList struct {
	Projects  []map[string]any `json:"projects"`
	Links     projectListLinks `json:"links"`
	Truncated bool             `json:"truncated,omitempty"`
}

type projectResponse struct {
	Project map[string]any `json:"project"`
}

func (h handler) listTokenProjects(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	projects, err := h.service.ListTokenProjects(token)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:get_auth_projects", "Unable to list projects.")
		return
	}
	writeJSON(w, r, http.StatusOK, h.projectList(r, projects, appidentity.ListPage{}))
}

func (h handler) listUserProjects(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	query := requestQuery(r)
	projects, page, err := h.service.ListUserProjects(token, pathParam(r, "userID"),
		appidentity.NewListFilters(query, appidentity.UserProjectListFilters...), query.Get("limit"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_user_projects", "Unable to list projects.")
		return
	}
	writeJSON(w, r, http.StatusOK, h.projectList(r, projects, page))
}

func (h handler) createProject(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, projectCreateSchema)
	if !ok {
		return
	}
	project, err := h.service.CreateProject(token, body)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:create_project", "Unable to create the project.")
		return
	}
	writeJSON(w, r, http.StatusCreated, projectResponse{Project: h.projectBody(r, project)})
}

func (h handler) deleteProject(w http.ResponseWriter, r *http.Request) {
	if err := h.service.DeleteProject(authToken(r), pathParam(r, "projectID")); err != nil {
		h.writeServiceError(w, r, err, "identity:delete_project", "Unable to delete the project.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) projectBody(r *http.Request, project domainidentity.ProjectRecord) map[string]any {
	body := appidentity.ProjectTarget(project)
	body["links"] = projectLinks{Self: h.endpointURL(r, identityPath+"/projects/"+project.ID)}
	return body
}

func (h handler) projectList(
	r *http.Request, projects []domainidentity.ProjectRecord, page appidentity.ListPage,
) projectList {
	bodies := make([]map[string]any, 0, len(projects))
	for _, project := range projects {
		bodies = append(bodies, h.projectBody(r, project))
	}
	lastID := ""
	if len(projects) > 0 {
		lastID = projects[len(projects)-1].ID
	}
	return projectList{Projects: bodies, Links: h.pageLinks(r, lastID, page), Truncated: page.Truncated}
}

func (h handler) requestURL(r *http.Request) string {
	self := h.endpointURL(r, r.URL.Path)
	if r.URL.RawQuery != "" {
		self += "?" + r.URL.RawQuery
	}
	return self
}

func authToken(r *http.Request) string {
	tokens := r.Header.Values("X-Auth-Token")
	if len(tokens) != 1 {
		return ""
	}
	return tokens[0]
}
