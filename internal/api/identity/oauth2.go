package identity

import (
	"errors"
	"net/http"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	"github.com/go-chi/chi/v5"
)

const oauth2TokenPath = identityPath + "/OS-OAUTH2/token"

const oauth2OtherErrorMessage = "An unknown error occurred and failed to get an OAuth2.0 access token."

func registerOAuth2(router chi.Router, h handler) {
	router.Post(oauth2TokenPath, h.issueOAuth2Token)
	for _, method := range []string{
		http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPatch, http.MethodDelete,
	} {
		router.MethodFunc(method, oauth2TokenPath, func(w http.ResponseWriter, r *http.Request) {
			h.writeOAuth2Error(w, r, http.StatusMethodNotAllowed, "other_error",
				"The method is not allowed for the requested URL.")
		})
	}
	router.Options(oauth2TokenPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS")
		w.WriteHeader(http.StatusOK)
	})
}

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249, api/os_oauth2.py.
// This endpoint uses form fields and its own flat error representation.
func (h handler) issueOAuth2Token(w http.ResponseWriter, r *http.Request) {
	form, err := readOAuth2Form(r)
	if err != nil {
		h.writeError(w, r, http.StatusRequestEntityTooLarge,
			"The data value transmitted exceeds the capacity limit.")
		return
	}
	grant, present := form["grant_type"]
	if !present {
		h.writeOAuth2Error(w, r, http.StatusBadRequest, "invalid_request", "The parameter grant_type is required.")
		return
	}
	if grant != "client_credentials" {
		h.writeOAuth2Error(w, r, http.StatusBadRequest, "unsupported_grant_type",
			"The parameter grant_type "+grant+" is not supported.")
		return
	}
	clientID, secret := form["client_id"], form["client_secret"]
	if username, password, ok := oauth2BasicCredentials(r.Header.Get("Authorization")); ok {
		clientID, secret = username, password
	}
	if clientID == "" || secret == "" {
		h.writeOAuth2Error(w, r, http.StatusUnauthorized, "invalid_client", "Client authentication failed.")
		return
	}
	issued, err := h.service.AuthenticateOAuth2WithReceipt(clientID, secret, r.Header.Get("Openstack-Auth-Receipt"))
	if err != nil {
		var authentication appidentity.AuthenticationError
		var insufficient appidentity.InsufficientAuthMethodsError
		switch {
		case errors.As(err, &insufficient):
			h.writeOAuth2Error(w, r, http.StatusUnauthorized, "invalid_client", insufficient.Error())
		case errors.As(err, &authentication):
			h.writeOAuth2Error(w, r, http.StatusUnauthorized, "invalid_client", authentication.Message)
		case errors.Is(err, appidentity.ErrApplicationCredentialNotFound), errors.Is(err, appidentity.ErrNotFound),
			errors.As(err, new(appidentity.SubjectTokenError)):
			h.writeOAuth2Error(w, r, http.StatusNotFound, "other_error", oauth2OtherErrorMessage)
		case errors.Is(err, appidentity.ErrInvalidCredentials):
			h.writeOAuth2Error(w, r, http.StatusUnauthorized, "invalid_client", "Invalid application credential ID or secret")
		case errors.Is(err, appidentity.ErrNoProjectAccess):
			h.writeOAuth2Error(w, r, http.StatusUnauthorized, "invalid_client", unauthorizedMessage)
		default:
			h.writeOAuth2Error(w, r, http.StatusInternalServerError, "other_error", oauth2OtherErrorMessage)
		}
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"access_token": issued.Token.ID, "token_type": "Bearer", "expires_in": issued.ExpiresIn,
	})
}

func (h handler) writeOAuth2Error(w http.ResponseWriter, r *http.Request, status int, title, message string) {
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Keystone uri=\""+h.endpointURL(r, identityPath)+"\"")
	}
	writeJSON(w, r, status, map[string]string{"error": title, "error_description": message})
}
