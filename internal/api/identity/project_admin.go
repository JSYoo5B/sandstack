package identity

import (
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func registerProjectAdministration(router chi.Router, h handler) {
	list := router.With(h.checkSubject(appidentity.SubjectUnlessDomainScoped))
	projectsPath := identityPath + "/projects"
	projectPath := projectsPath + "/{projectID}"
	getAndHead(list, projectsPath, h.listProjects)
	router.Patch(projectPath, h.updateProject)
	router.Put(projectPath+"/tags", h.replaceProjectTags)
	router.Delete(projectPath+"/tags", h.clearProjectTags)
	getAndHead(router, projectPath+"/tags/{tag}", h.getProjectTag)
	router.Put(projectPath+"/tags/{tag}", h.addProjectTag)
	router.Delete(projectPath+"/tags/{tag}", h.removeProjectTag)
}

func (h handler) listProjects(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	query := requestQuery(r)
	if detail, valid := projectListQuerySchema.validate(firstValues(query)); !valid {
		h.writeError(w, r, http.StatusBadRequest, detail)
		return
	}
	tags := map[string]string{}
	for _, name := range appidentity.ProjectTagFilters {
		if values, given := query[name]; given {
			tags[name] = values[0]
		}
	}
	projects, page, err := h.service.ListProjects(token, appidentity.ProjectListQuery{
		Filters: appidentity.NewListFilters(query, appidentity.ProjectListFilters...),
		Tags:    tags,
		Page:    pageRequest(query),
	})
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_projects", "Unable to list projects.")
		return
	}
	writeJSON(w, r, http.StatusOK, h.projectList(r, projects, page))
}

func (h handler) getProject(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	query := requestQuery(r)
	detail, err := h.service.GetProjectDetail(token, pathParam(r, "projectID"), appidentity.ProjectView{
		ParentsAsList: queryFlag(query, "parents_as_list"),
		ParentsAsIDs:  queryFlag(query, "parents_as_ids"),
		SubtreeAsList: queryFlag(query, "subtree_as_list"),
		SubtreeAsIDs:  queryFlag(query, "subtree_as_ids"),
		IncludeLimits: queryFlag(query, "include_limits"),
	})
	if err != nil {
		h.writeServiceError(w, r, err, "identity:get_project", "Unable to get the project.")
		return
	}
	body := h.projectBody(r, detail.Project)
	switch {
	case detail.View.ParentsAsList:
		body["parents"] = h.projectMembers(r, detail.Parents, detail)
	case detail.View.ParentsAsIDs:
		body["parents"] = treeOrNil(detail.ParentIDs)
	}
	switch {
	case detail.View.SubtreeAsList:
		body["subtree"] = h.projectMembers(r, detail.Subtree, detail)
	case detail.View.SubtreeAsIDs:
		body["subtree"] = treeOrNil(detail.SubtreeIDs)
	}
	writeJSON(w, r, http.StatusOK, projectResponse{Project: body})
}

func (h handler) updateProject(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, projectUpdateSchema)
	if !ok {
		return
	}
	project, err := h.service.UpdateProject(token, pathParam(r, "projectID"), body)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:update_project", "Unable to update the project.")
		return
	}
	body = h.projectBody(r, project)
	extra := map[string]any(project.Extra.Clone())
	if extra == nil {
		extra = map[string]any{}
	}
	body["extra"] = extra
	writeJSON(w, r, http.StatusOK, projectResponse{Project: body})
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
	writeJSON(w, r, http.StatusOK, h.projectTags(r, tags))
}

func (h handler) replaceProjectTags(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, projectTagsUpdateSchema)
	if !ok {
		return
	}
	value, given := body["tags"]
	if !given {
		value = map[string]any{}
	}
	var tags []string
	if items, isList := value.([]any); isList {
		for _, item := range items {
			tags = append(tags, item.(string))
		}
	}
	stored, err := h.service.ReplaceProjectTags(token, pathParam(r, "projectID"), func() error {
		return legacyValidate(projectTagListLegacySchema, value)
	}, tags)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:update_project_tags", "Unable to update project tags.")
		return
	}
	writeJSON(w, r, http.StatusOK, h.projectTags(r, stored))
}

func (h handler) clearProjectTags(w http.ResponseWriter, r *http.Request) {
	if err := h.service.ClearProjectTags(authToken(r), pathParam(r, "projectID")); err != nil {
		h.writeServiceError(w, r, err, "identity:delete_project_tags", "Unable to delete project tags.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) getProjectTag(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	if err := h.service.GetProjectTag(token, pathParam(r, "projectID"), pathParam(r, "tag")); err != nil {
		h.writeServiceError(w, r, err, "identity:get_project_tag", "Unable to get the project tag.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) addProjectTag(w http.ResponseWriter, r *http.Request) {
	projectID, tag := pathParam(r, "projectID"), pathParam(r, "tag")
	err := h.service.AddProjectTag(authToken(r), projectID, tag, appidentity.ProjectTagChecks{
		Tag: func() error { return legacyValidate(projectTagLegacySchema, tag) },
		List: func(tags []string) error {
			items := make([]any, 0, len(tags))
			for _, item := range tags {
				items = append(items, item)
			}
			return legacyValidate(projectTagListLegacySchema, items)
		},
	})
	if err != nil {
		h.writeServiceError(w, r, err, "identity:create_project_tag", "Unable to create the project tag.")
		return
	}
	w.Header().Set("Location", h.endpointURL(r, identityPath+"/"+projectID+"/tags/"+tag))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
}

func (h handler) removeProjectTag(w http.ResponseWriter, r *http.Request) {
	err := h.service.RemoveProjectTag(authToken(r), pathParam(r, "projectID"), pathParam(r, "tag"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:delete_project_tag", "Unable to delete the project tag.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) projectTags(r *http.Request, tags []string) any {
	if tags == nil {
		tags = []string{}
	}
	self := h.endpointURL(r, identityPath)
	if r.URL.RawQuery != "" {
		self += "?" + r.URL.RawQuery
	}
	return struct {
		Links projectLinks `json:"links"`
		Tags  []string     `json:"tags"`
	}{Links: projectLinks{Self: self}, Tags: tags}
}

func (h handler) projectMembers(
	r *http.Request, projects []domainidentity.ProjectRecord, detail appidentity.ProjectDetail,
) []map[string]any {
	members := make([]map[string]any, 0, len(projects))
	for _, project := range projects {
		body := h.projectBody(r, project)
		if detail.View.IncludeLimits {
			body["limits"] = embeddedLimits(detail.Limits[project.ID])
		}
		members = append(members, map[string]any{"project": body})
	}
	return members
}

func treeOrNil(tree map[string]any) any {
	if tree == nil {
		return nil
	}
	return tree
}

func queryFlag(query url.Values, name string) bool {
	values, given := query[name]
	return given && (len(values) == 0 || values[0] != "0")
}

func firstValues(query url.Values) *object {
	keys := make([]string, 0, len(query))
	for key := range query {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	values := &object{values: map[string]any{}}
	for _, key := range keys {
		if len(query[key]) > 0 {
			values.keys = append(values.keys, key)
			values.values[key] = query[key][0]
		}
	}
	return values
}

func uuidLike(value string) bool {
	normalized := strings.ReplaceAll(strings.ReplaceAll(value, "urn:", ""), "uuid:", "")
	normalized = strings.ToLower(strings.ReplaceAll(strings.Trim(normalized, "{}"), "-", ""))
	if len(normalized) != 32 {
		return false
	}
	for _, r := range normalized {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}
