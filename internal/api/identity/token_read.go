package identity

import (
	"errors"
	"net/http"
	"strings"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

func (h handler) getToken(w http.ResponseWriter, r *http.Request) {
	action := "identity:validate_token"
	if r.Method == http.MethodHead {
		action = "identity:check_token"
	}
	request, ok := h.subjectRequest(w, r, action)
	if !ok {
		return
	}
	token, err := h.service.GetToken(request)
	if err != nil {
		h.writeTokenError(w, r, action, err)
		return
	}
	w.Header().Set("X-Subject-Token", token.ID)
	writeJSON(w, r, http.StatusOK, h.describeToken(r, token))
}

func (h handler) subjectRequest(
	w http.ResponseWriter, r *http.Request, action string,
) (appidentity.SubjectTokenRequest, bool) {
	caller, ok := h.requireToken(w, r)
	if !ok {
		return appidentity.SubjectTokenRequest{}, false
	}
	request := appidentity.SubjectTokenRequest{
		Caller: caller, AllowExpired: allowExpiredSubject(r), Action: action,
		AccessRules: r.Header.Get("OpenStack-Identity-Access-Rules"),
	}
	if len(r.Header.Values("X-Subject-Token")) > 0 {
		subject := r.Header.Get("X-Subject-Token")
		request.Subject = &subject
	}
	return request, true
}

const (
	tokenValidationFailed = "Failed to validate token"
	tokenUnrecognized     = "Could not recognize Fernet token"
)

func allowExpiredSubject(r *http.Request) bool {
	return tokenQueryFlag(r.URL.Query().Get("allow_expired"), false)
}

func tokenQueryFlag(value string, defaultValue bool) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "t", "true", "on", "y", "yes":
		return true
	case "0", "f", "false", "off", "n", "no":
		return false
	default:
		return defaultValue
	}
}

func (h handler) writeTokenError(w http.ResponseWriter, r *http.Request, action string, err error) {
	var dependency appidentity.SubjectTokenError
	switch {
	case errors.Is(err, appidentity.ErrEmptySubjectToken):
		h.writeError(w, r, http.StatusNotFound, "No token in the request")
	case errors.Is(err, appidentity.ErrUnrecognizedSubjectToken):
		h.writeError(w, r, http.StatusNotFound, tokenUnrecognized)
	case errors.Is(err, appidentity.ErrSubjectTokenNotFound):
		h.writeError(w, r, http.StatusNotFound, tokenValidationFailed)
	case errors.As(err, &dependency):
		h.writeError(w, r, http.StatusNotFound, dependency.Message)
	default:
		h.writeServiceError(w, r, err, action, "Unable to validate the subject token.")
	}
}
