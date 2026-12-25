package identity

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var (
	groupNameSchema = schema{types: []string{"string"}, minLength: 1, maxLength: 255, pattern: `[\S]+`}

	groupCreateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "group", schema: schema{
			types: []string{"object"},
			properties: []property{
				{name: "domain_id", schema: userDomainIDSchema},
				{name: "description", schema: schema{types: []string{"string", "null"}}},
				{name: "name", schema: groupNameSchema},
			},
			required: []string{"name"},
		}}},
		required:             []string{"group"},
		additionalProperties: &closed,
	}

	groupUpdateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "group", schema: schema{
			types: []string{"object"},
			properties: []property{
				{name: "description", schema: schema{types: []string{"string", "null"}}},
				{name: "name", schema: groupNameSchema},
			},
			minProperties: 1,
		}}},
		required:             []string{"group"},
		additionalProperties: &closed,
	}
)

func registerGroups(router chi.Router, h handler) {
	subject := router.With(h.checkSubject(appidentity.SubjectAlways))
	list := router.With(h.checkSubject(appidentity.SubjectUnlessDomainScoped))
	groupsPath := identityPath + "/groups"
	groupPath := groupsPath + "/{groupID}"
	memberPath := groupPath + "/users/{userID}"
	getAndHead(list, groupsPath, h.listGroups)
	router.Post(groupsPath, h.createGroup)
	getAndHead(router, groupPath, h.getGroup)
	router.Patch(groupPath, h.updateGroup)
	subject.Delete(groupPath, h.deleteGroup)
	getAndHead(router, groupPath+"/users", h.listGroupUsers)
	getAndHead(router, memberPath, h.checkGroupMember)
	router.Put(memberPath, h.addGroupMember)
	router.Delete(memberPath, h.removeGroupMember)
}

var groupListQuerySchema = schema{
	types: []string{"object"},
	properties: []property{
		{name: "domain_id", schema: idStringSchema},
		{name: "name", schema: schema{types: []string{"string"}, minLength: 1, maxLength: 255, pattern: `[\S]+`}},
		{name: "marker", schema: schema{types: []string{"string"}}},
		{name: "limit", schema: schema{types: []string{"integer", "string"}}},
		{name: "sort_key", schema: schema{types: []string{"string"}}},
		{name: "sort_dir", schema: schema{types: []string{"string"}, enum: []any{"asc", "desc"}}},
	},
}

type groupResponse struct {
	Group map[string]any `json:"group"`
}

func (h handler) listGroups(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	query := requestQuery(r)
	if detail, valid := groupListQuerySchema.validate(queryObject(query)); !valid {
		h.writeError(w, r, http.StatusBadRequest, detail)
		return
	}
	groups, page, err := h.service.ListGroups(token, appidentity.GroupFilter{
		DomainIDs: query["domain_id"],
		Names:     query["name"],
		Inexact:   appidentity.InexactListFilters(query, "domain_id", "name"),
	}, pageRequest(query))
	if err != nil {
		h.writeGroupError(w, r, err, "identity:list_groups", "Unable to list groups.")
		return
	}
	h.writeGroupList(w, r, groups, page, nil)
}

func (h handler) createGroup(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, groupCreateSchema)
	if !ok {
		return
	}
	group, err := h.service.CreateGroup(token, body)
	if err != nil {
		h.writeGroupError(w, r, err, "identity:create_group", "Unable to create the group.")
		return
	}
	writeJSON(w, r, http.StatusCreated, groupResponse{Group: h.groupBody(r, group)})
}

func (h handler) getGroup(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	group, err := h.service.GetGroup(token, pathParam(r, "groupID"))
	if err != nil {
		h.writeGroupError(w, r, err, "identity:get_group", "Unable to get the group.")
		return
	}
	writeJSON(w, r, http.StatusOK, groupResponse{Group: h.groupBody(r, group)})
}

func (h handler) updateGroup(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, groupUpdateSchema)
	if !ok {
		return
	}
	group, err := h.service.UpdateGroup(token, pathParam(r, "groupID"), body)
	if err != nil {
		h.writeGroupError(w, r, err, "identity:update_group", "Unable to update the group.")
		return
	}
	writeJSON(w, r, http.StatusOK, groupResponse{Group: h.groupBody(r, group)})
}

func (h handler) deleteGroup(w http.ResponseWriter, r *http.Request) {
	if err := h.service.DeleteGroup(authToken(r), pathParam(r, "groupID")); err != nil {
		h.writeGroupError(w, r, err, "identity:delete_group", "Unable to delete the group.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) listGroupUsers(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	query := requestQuery(r)
	users, page, err := h.service.ListGroupUsers(token, pathParam(r, "groupID"), appidentity.GroupUserFilter{
		DomainIDs:         query["domain_id"],
		Enabled:           query["enabled"],
		Names:             query["name"],
		PasswordExpiresAt: query["password_expires_at"],
		Inexact:           appidentity.InexactListFilters(query, "domain_id", "enabled", "name"),
	}, query.Get("limit"))
	if err != nil {
		h.writeGroupError(w, r, err, "identity:list_users_in_group", "Unable to list users.")
		return
	}
	bodies := make([]map[string]any, 0, len(users))
	for _, user := range users {
		bodies = append(bodies, h.userBody(r, user))
	}
	writeJSON(w, r, http.StatusOK, userList{
		Users: bodies, Truncated: truncatedFlag(page),
		Links: h.pageLinks(r, lastID(users, func(user domainidentity.UserRecord) string { return user.ID }), page),
	})
}

func (h handler) checkGroupMember(w http.ResponseWriter, r *http.Request) {
	h.membership(w, r, "identity:check_user_in_group", h.service.CheckGroupMember)
}

func (h handler) addGroupMember(w http.ResponseWriter, r *http.Request) {
	h.membership(w, r, "identity:add_user_to_group", h.service.AddGroupMember)
}

func (h handler) removeGroupMember(w http.ResponseWriter, r *http.Request) {
	h.membership(w, r, "identity:remove_user_from_group", h.service.RemoveGroupMember)
}

func (h handler) membership(
	w http.ResponseWriter, r *http.Request, action string, change func(token, groupID, userID string) error,
) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	if err := change(token, pathParam(r, "groupID"), pathParam(r, "userID")); err != nil {
		h.writeGroupError(w, r, err, action, "Unable to change the group membership.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) writeGroupError(w http.ResponseWriter, r *http.Request, err error, action, failure string) {
	var membership appidentity.MembershipNotFoundError
	if errors.As(err, &membership) {
		h.writeError(w, r, http.StatusNotFound, membership.Error())
		return
	}
	h.writeServiceError(w, r, err, action, failure)
}

func (h handler) groupBody(r *http.Request, group domainidentity.GroupRecord) map[string]any {
	body := appidentity.GroupTarget(group)
	body["links"] = projectLinks{Self: h.endpointURL(r, identityPath+"/groups/"+group.ID)}
	return body
}

const membershipTimeLayout = "2006-01-02T15:04:05.000000"

func (h handler) writeGroupList(
	w http.ResponseWriter, r *http.Request, groups []domainidentity.GroupRecord,
	page appidentity.ListPage, extra map[string]any,
) {
	bodies := make([]map[string]any, 0, len(groups))
	for _, group := range groups {
		body := h.groupBody(r, group)
		for key, value := range extra {
			body[key] = value
		}
		if group.MembershipExpiresAt != nil {
			body["membership_expires_at"] = group.MembershipExpiresAt.Format(membershipTimeLayout)
		}
		bodies = append(bodies, body)
	}
	writeJSON(w, r, http.StatusOK, struct {
		Groups    []map[string]any `json:"groups"`
		Links     projectListLinks `json:"links"`
		Truncated bool             `json:"truncated,omitempty"`
	}{
		Groups: bodies, Truncated: page.Truncated,
		Links: h.pageLinks(r, lastID(groups, func(group domainidentity.GroupRecord) string { return group.ID }), page),
	})
}
