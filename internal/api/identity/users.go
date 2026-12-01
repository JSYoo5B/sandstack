package identity

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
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
	user, err := h.service.GetUser(token, chi.URLParam(r, "userID"))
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
