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
	Projects []map[string]any `json:"projects"`
	Links    projectListLinks `json:"links"`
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
		h.writeServiceError(w, r, err, "identity:list_user_projects", "Unable to list projects.")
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
		h.writeServiceError(w, r, err, "identity:get_project", "Unable to get the project.")
		return
	}
	writeJSON(w, r, http.StatusOK, projectResponse{Project: h.projectBody(r, project)})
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

func (h handler) listProjectTags(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	tags, err := h.service.ListProjectTags(token, pathParam(r, "projectID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_project_tags", "Unable to list project tags.")
		return
	}
	writeJSON(w, r, http.StatusOK, struct {
		Links projectLinks `json:"links"`
		Tags  []string     `json:"tags"`
	}{Links: projectLinks{Self: h.endpointURL(r, identityPath)}, Tags: tags})
}

func (h handler) createProjectUserGrant(w http.ResponseWriter, r *http.Request) {
	if err := h.service.CreateProjectUserGrant(authToken(r), projectUserGrant(r)); err != nil {
		h.writeServiceError(w, r, err, "identity:create_grant", "Unable to create the grant.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) deleteProjectUserGrant(w http.ResponseWriter, r *http.Request) {
	if err := h.service.DeleteProjectUserGrant(authToken(r), projectUserGrant(r)); err != nil {
		h.writeServiceError(w, r, err, "identity:revoke_grant", "Unable to revoke the grant.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func projectUserGrant(r *http.Request) appidentity.ProjectUserGrant {
	return appidentity.ProjectUserGrant{
		ProjectID: pathParam(r, "projectID"),
		UserID:    pathParam(r, "userID"),
		RoleID:    pathParam(r, "roleID"),
	}
}

func (h handler) projectBody(r *http.Request, project domainidentity.ProjectRecord) map[string]any {
	body := appidentity.ProjectTarget(project)
	body["links"] = projectLinks{Self: h.endpointURL(r, identityPath+"/projects/"+project.ID)}
	return body
}

func (h handler) projectList(r *http.Request, projects []domainidentity.ProjectRecord) projectList {
	bodies := make([]map[string]any, 0, len(projects))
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

func authToken(r *http.Request) string {
	tokens := r.Header.Values("X-Auth-Token")
	if len(tokens) != 1 {
		return ""
	}
	return tokens[0]
}

func (h handler) bodyToken(w http.ResponseWriter, r *http.Request) (string, bool) {
	token := authToken(r)
	if token == "" && len(r.Header.Values("X-Auth-Token")) == 0 {
		return "", true
	}
	if err := h.service.Validate(token); err != nil {
		h.writeError(w, r, http.StatusUnauthorized, unauthorizedMessage)
		return "", false
	}
	return token, true
}

func (h handler) readBody(w http.ResponseWriter, r *http.Request, requestSchema schema) (map[string]any, bool) {
	body, message := readJSONObject(w, r)
	if message != "" {
		h.writeError(w, r, http.StatusBadRequest, message)
		return nil, false
	}
	if detail, valid := requestSchema.validate(body); !valid {
		h.writeError(w, r, http.StatusBadRequest, detail)
		return nil, false
	}
	return plain(body).(map[string]any), true
}
