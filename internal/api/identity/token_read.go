package identity

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

func (h handler) getToken(w http.ResponseWriter, r *http.Request) {
	caller, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	action := "identity:validate_token"
	if r.Method == http.MethodHead {
		action = "identity:check_token"
	}
	if len(r.Header.Values("X-Subject-Token")) == 0 {
		h.writeReadError(w, r, appidentity.ErrForbidden, action, "Unable to validate the subject token.")
		return
	}
	subject := r.Header.Get("X-Subject-Token")
	allowExpired := false
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("allow_expired"))) {
	case "1", "t", "true", "on", "y", "yes":
		allowExpired = true
	}
	token, err := h.service.GetToken(caller, subject, allowExpired)
	switch {
	case errors.Is(err, appidentity.ErrEmptySubjectToken):
		h.writeError(w, r, http.StatusNotFound, "No token in the request")
		return
	case errors.Is(err, appidentity.ErrSubjectTokenNotFound):
		h.writeError(w, r, http.StatusNotFound, fmt.Sprintf("Could not find token: %s.", subject))
		return
	case err != nil:
		h.writeReadError(w, r, err, action, "Unable to validate the subject token.")
		return
	}
	w.Header().Set("X-Subject-Token", token.ID)
	writeJSON(w, r, http.StatusOK, h.describeToken(r, token))
}
