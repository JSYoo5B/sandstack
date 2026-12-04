package identity

import (
	"net/http"
	"time"
)

type userBody struct {
	ID                string         `json:"id"`
	Name              string         `json:"name"`
	DomainID          string         `json:"domain_id"`
	Enabled           bool           `json:"enabled"`
	Options           map[string]any `json:"options"`
	PasswordExpiresAt *time.Time     `json:"password_expires_at"`
	Links             projectLinks   `json:"links"`
}

type userResponse struct {
	User userBody `json:"user"`
}

func (h handler) getUser(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	user, err := h.service.GetUser(token, pathParam(r, "userID"))
	if err != nil {
		h.writeReadError(w, r, err, "identity:get_user", "Unable to get the user.")
		return
	}
	writeJSON(w, r, http.StatusOK, userResponse{User: userBody{
		ID:       user.ID,
		Name:     user.Name,
		DomainID: user.Domain.ID,
		Enabled:  true,
		Options:  map[string]any{},
		Links:    projectLinks{Self: h.endpointURL(r, identityPath+"/users/"+user.ID)},
	}})
}

type groupBody struct {
	ID       string       `json:"id"`
	Name     string       `json:"name"`
	DomainID string       `json:"domain_id"`
	Links    projectLinks `json:"links"`
}

func (h handler) listUserGroups(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	groups, err := h.service.ListUserGroups(token, pathParam(r, "userID"))
	if err != nil {
		h.writeReadError(w, r, err, "identity:list_groups_for_user", "Unable to list groups.")
		return
	}
	bodies := make([]groupBody, 0, len(groups))
	for _, group := range groups {
		bodies = append(bodies, groupBody{
			ID: group.ID, Name: group.Name, DomainID: group.DomainID,
			Links: projectLinks{Self: h.endpointURL(r, identityPath+"/groups/"+group.ID)},
		})
	}
	writeJSON(w, r, http.StatusOK, struct {
		Groups []groupBody      `json:"groups"`
		Links  projectListLinks `json:"links"`
	}{Groups: bodies, Links: projectListLinks{Self: h.requestURL(r)}})
}
