package identity

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var (
	roleOptionsSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "immutable", schema: schema{
			types: []string{"boolean", "null"}, enum: []any{true, false, nil},
		}}},
		additionalProperties: &closed,
	}

	roleProperties = []property{
		{name: "name", schema: schema{types: []string{"string"}, minLength: 1, maxLength: 255, pattern: `[\S]+`}},
		{name: "description", schema: schema{types: []string{"string", "null"}}},
		{name: "domain_id", schema: nullable(idStringSchema)},
		{name: "options", schema: roleOptionsSchema},
	}

	roleCreateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "role", schema: schema{
			types: []string{"object"}, properties: roleProperties, required: []string{"name"},
		}}},
		required:             []string{"role"},
		additionalProperties: &closed,
	}

	roleUpdateSchema = schema{
		types:                []string{"object"},
		properties:           []property{{name: "role", schema: schema{types: []string{"object"}, properties: roleProperties}}},
		required:             []string{"role"},
		additionalProperties: &closed,
	}

	roleListQuerySchema = schema{
		types: []string{"object"},
		properties: []property{
			{name: "name", schema: schema{types: []string{"string"}, minLength: 1, maxLength: 255, pattern: `[\S]+`}},
			{name: "domain_id", schema: idStringSchema},
		},
	}

	roleListFilters = []string{"name", "domain_id"}
)

type roleResponse struct {
	Role map[string]any `json:"role"`
}

type roleList struct {
	Roles     []map[string]any `json:"roles"`
	Links     projectListLinks `json:"links"`
	Truncated bool             `json:"truncated,omitempty"`
}

type roleReference struct {
	ID    string       `json:"id"`
	Links projectLinks `json:"links"`
	Name  string       `json:"name"`
}

type roleInferenceBody struct {
	PriorRole roleReference `json:"prior_role"`
	Implies   any           `json:"implies"`
}

type roleInferenceResponse struct {
	RoleInference roleInferenceBody `json:"role_inference"`
	Links         projectLinks      `json:"links"`
}

func registerRoles(router chi.Router, h handler) {
	subject := router.With(h.checkSubject(appidentity.SubjectAlways))
	rolesPath := identityPath + "/roles"
	rolePath := rolesPath + "/{roleID}"
	impliesPath := rolesPath + "/{priorRoleID}/implies"
	impliedPath := impliesPath + "/{impliedRoleID}"
	getAndHead(subject, rolesPath, h.listRoles)
	router.Post(rolesPath, h.createRole)
	getAndHead(subject, rolePath, h.getRole)
	subject.Patch(rolePath, h.updateRole)
	subject.Delete(rolePath, h.deleteRole)
	getAndHead(router, impliesPath, h.listImpliedRoles)
	router.Get(impliedPath, h.getImpliedRole)
	router.Head(impliedPath, h.checkImpliedRole)
	router.Put(impliedPath, h.createImpliedRole)
	router.Delete(impliedPath, h.deleteImpliedRole)
	getAndHead(subject, identityPath+"/role_inferences", h.listRoleInferences)
}

func (h handler) listRoles(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	pairs := orderedQuery(r.URL.RawQuery)
	query := &object{values: map[string]any{}}
	for _, pair := range pairs {
		if _, seen := query.values[pair[0]]; !seen && (pair[0] == "name" || pair[0] == "domain_id") {
			query.keys = append(query.keys, pair[0])
			query.values[pair[0]] = pair[1]
		}
	}
	if detail, valid := roleListQuerySchema.validate(query); !valid {
		h.writeError(w, r, http.StatusBadRequest, detail)
		return
	}
	request := appidentity.RoleListRequest{PolicyValues: map[string]string{}}
	for key, value := range query.values {
		request.PolicyValues[key] = value.(string)
	}
	request.DomainScoped = request.PolicyValues["domain_id"] != ""
	request.Limit = r.URL.Query().Get("limit")
	for _, pair := range pairs {
		if filter, supported := roleQueryFilter(pair[0], pair[1]); supported {
			request.Filters = append(request.Filters, filter)
		}
	}
	action := "identity:list_roles"
	if request.DomainScoped {
		action = "identity:list_domain_roles"
	}
	roles, page, err := h.service.ListRoles(token, request)
	if err != nil {
		h.writeServiceError(w, r, err, action, "Unable to list roles.")
		return
	}
	bodies := make([]map[string]any, 0, len(roles))
	for _, role := range roles {
		bodies = append(bodies, h.roleBody(r, role))
	}
	writeJSON(w, r, http.StatusOK, roleList{
		Roles: bodies, Truncated: page.Truncated,
		Links: h.pageLinks(r, lastID(roles, func(role domainidentity.RoleRecord) string { return role.ID }), page),
	})
}

func orderedQuery(raw string) [][2]string {
	var pairs [][2]string
	for _, part := range strings.Split(raw, "&") {
		if part == "" {
			continue
		}
		key, value, _ := strings.Cut(part, "=")
		key, keyErr := url.QueryUnescape(key)
		value, valueErr := url.QueryUnescape(value)
		if keyErr != nil || valueErr != nil {
			continue
		}
		pairs = append(pairs, [2]string{key, value})
	}
	return pairs
}

func roleQueryFilter(key, value string) (appidentity.RoleQueryFilter, bool) {
	for _, attribute := range roleListFilters {
		if key == attribute {
			return appidentity.RoleQueryFilter{
				Attribute: attribute, Comparator: "equals", Value: value, CaseSensitive: true,
			}, true
		}
		comparator, inexact := strings.CutPrefix(key, attribute+"__")
		if !inexact {
			continue
		}
		filter := appidentity.RoleQueryFilter{Attribute: attribute, Value: value, CaseSensitive: true}
		if insensitive, found := strings.CutPrefix(comparator, "i"); found {
			filter.CaseSensitive = false
			comparator = insensitive
		}
		filter.Comparator = comparator
		return filter, true
	}
	return appidentity.RoleQueryFilter{}, false
}

func (h handler) createRole(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, roleCreateSchema)
	if !ok {
		return
	}
	action := "identity:create_role"
	if role, _ := body["role"].(map[string]any); role != nil {
		if domainID, _ := role["domain_id"].(string); domainID != "" {
			action = "identity:create_domain_role"
		}
	}
	if action == "identity:create_role" && !h.acceptSubject(w, r, appidentity.SubjectAlways) {
		return
	}
	role, err := h.service.CreateRole(token, body)
	if err != nil {
		h.writeServiceError(w, r, err, action, "Unable to create the role.")
		return
	}
	writeJSON(w, r, http.StatusCreated, roleResponse{Role: h.roleBody(r, role)})
}

func (h handler) getRole(w http.ResponseWriter, r *http.Request) {
	role, err := h.service.GetRole(authToken(r), pathParam(r, "roleID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:get_role", "Unable to get the role.")
		return
	}
	writeJSON(w, r, http.StatusOK, roleResponse{Role: h.roleBody(r, role)})
}

func (h handler) updateRole(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, roleUpdateSchema)
	if !ok {
		return
	}
	if patch, _ := body["role"].(map[string]any); len(patch) == 0 {
		h.writeError(w, r, http.StatusBadRequest,
			"Invalid input for field/attribute role. Value: {}. {} should be non-empty")
		return
	}
	role, err := h.service.UpdateRole(token, pathParam(r, "roleID"), body)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:update_role", "Unable to update the role.")
		return
	}
	writeJSON(w, r, http.StatusOK, roleResponse{Role: h.roleBody(r, role)})
}

func (h handler) deleteRole(w http.ResponseWriter, r *http.Request) {
	if err := h.service.DeleteRole(authToken(r), pathParam(r, "roleID")); err != nil {
		h.writeServiceError(w, r, err, "identity:delete_role", "Unable to delete the role.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) listImpliedRoles(w http.ResponseWriter, r *http.Request) {
	priorRoleID := pathParam(r, "priorRoleID")
	inference, err := h.service.ListImpliedRoles(authToken(r), priorRoleID)
	if err != nil {
		h.writeRoleInferenceError(w, r, err, "identity:list_implied_roles")
		return
	}
	implies := make([]roleReference, 0, len(inference.Implies))
	for _, implied := range inference.Implies {
		implies = append(implies, h.roleReference(r, implied))
	}
	writeJSON(w, r, http.StatusOK, roleInferenceResponse{
		RoleInference: roleInferenceBody{PriorRole: h.roleReference(r, inference.Prior), Implies: implies},
		Links:         projectLinks{Self: h.endpointURL(r, identityPath+"/roles/"+priorRoleID+"/implies")},
	})
}

func (h handler) getImpliedRole(w http.ResponseWriter, r *http.Request) {
	inference, err := h.service.GetImpliedRole(
		authToken(r), pathParam(r, "priorRoleID"), pathParam(r, "impliedRoleID"))
	if err != nil {
		h.writeRoleInferenceError(w, r, err, "identity:get_implied_role")
		return
	}
	writeJSON(w, r, http.StatusOK, h.impliedRoleResponse(r, inference))
}

func (h handler) checkImpliedRole(w http.ResponseWriter, r *http.Request) {
	err := h.service.CheckImpliedRole(authToken(r), pathParam(r, "priorRoleID"), pathParam(r, "impliedRoleID"))
	if err != nil {
		h.writeRoleInferenceError(w, r, err, "identity:check_implied_role")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) createImpliedRole(w http.ResponseWriter, r *http.Request) {
	inference, err := h.service.CreateImpliedRole(
		authToken(r), pathParam(r, "priorRoleID"), pathParam(r, "impliedRoleID"))
	if err != nil {
		h.writeRoleInferenceError(w, r, err, "identity:create_implied_role")
		return
	}
	writeJSON(w, r, http.StatusCreated, h.impliedRoleResponse(r, inference))
}

func (h handler) deleteImpliedRole(w http.ResponseWriter, r *http.Request) {
	err := h.service.DeleteImpliedRole(authToken(r), pathParam(r, "priorRoleID"), pathParam(r, "impliedRoleID"))
	if err != nil {
		h.writeRoleInferenceError(w, r, err, "identity:delete_implied_role")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) listRoleInferences(w http.ResponseWriter, r *http.Request) {
	inferences, err := h.service.ListRoleInferences(authToken(r))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_role_inference_rules", "Unable to list role inferences.")
		return
	}
	bodies := make([]roleInferenceBody, 0, len(inferences))
	for _, inference := range inferences {
		implies := make([]roleReference, 0, len(inference.Implies))
		for _, implied := range inference.Implies {
			implies = append(implies, h.roleReference(r, implied))
		}
		bodies = append(bodies, roleInferenceBody{PriorRole: h.roleReference(r, inference.Prior), Implies: implies})
	}
	writeJSON(w, r, http.StatusOK, struct {
		RoleInferences []roleInferenceBody `json:"role_inferences"`
	}{RoleInferences: bodies})
}

func (h handler) writeRoleInferenceError(w http.ResponseWriter, r *http.Request, err error, action string) {
	var missing appidentity.ImpliedRoleNotFoundError
	if errors.As(err, &missing) {
		h.writeError(w, r, http.StatusNotFound, missing.Error())
		return
	}
	h.writeServiceError(w, r, err, action, "Unable to process the implied role.")
}

func (h handler) impliedRoleResponse(r *http.Request, inference appidentity.RoleInference) roleInferenceResponse {
	implied := inference.Implies[0]
	return roleInferenceResponse{
		RoleInference: roleInferenceBody{
			PriorRole: h.roleReference(r, inference.Prior), Implies: h.roleReference(r, implied),
		},
		Links: projectLinks{
			Self: h.endpointURL(r, identityPath+"/roles/"+inference.Prior.ID+"/implies/"+implied.ID),
		},
	}
}

func (h handler) roleReference(r *http.Request, role domainidentity.RoleRecord) roleReference {
	return roleReference{
		ID: role.ID, Name: role.Name, Links: projectLinks{Self: h.endpointURL(r, identityPath+"/roles/"+role.ID)},
	}
}

func (h handler) roleBody(r *http.Request, role domainidentity.RoleRecord) map[string]any {
	body := appidentity.RoleTarget(role)
	body["links"] = projectLinks{Self: h.endpointURL(r, identityPath+"/roles/"+role.ID)}
	return body
}
