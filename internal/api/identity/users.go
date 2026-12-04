package identity

import (
	"net/http"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type userResponse struct {
	User map[string]any `json:"user"`
}

func (h handler) getUser(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	user, err := h.service.GetUser(token, pathParam(r, "userID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:get_user", "Unable to get the user.")
		return
	}
	writeJSON(w, r, http.StatusOK, userResponse{User: h.userBody(r, user)})
}

func (h handler) createUser(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, userCreateSchema)
	if !ok {
		return
	}
	user, err := h.service.CreateUser(token, body)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:create_user", "Unable to create the user.")
		return
	}
	writeJSON(w, r, http.StatusCreated, userResponse{User: h.userBody(r, user)})
}

func (h handler) deleteUser(w http.ResponseWriter, r *http.Request) {
	if err := h.service.DeleteUser(authToken(r), pathParam(r, "userID")); err != nil {
		h.writeServiceError(w, r, err, "identity:delete_user", "Unable to delete the user.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) userBody(r *http.Request, user domainidentity.UserRecord) map[string]any {
	body := appidentity.UserTarget(user)
	body["links"] = projectLinks{Self: h.endpointURL(r, identityPath+"/users/"+user.ID)}
	return body
}

func (h handler) listUserGroups(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	groups, err := h.service.ListUserGroups(token, pathParam(r, "userID"), appidentity.GroupFilter{
		Names: r.URL.Query()["name"],
	})
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_groups_for_user", "Unable to list groups.")
		return
	}
	h.writeGroupList(w, r, groups, map[string]any{"membership_expires_at": nil})
}
