package identity

import (
	"net/http"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

type authReceiptBody struct {
	Methods   []string        `json:"methods"`
	User      authReceiptUser `json:"user"`
	IssuedAt  string          `json:"issued_at"`
	ExpiresAt string          `json:"expires_at"`
}

type authReceiptUser struct {
	ID     string        `json:"id"`
	Name   string        `json:"name"`
	Domain namedResource `json:"domain"`
}

func (h handler) writeAuthReceipt(w http.ResponseWriter, r *http.Request, challenge appidentity.AuthReceiptChallenge) {
	w.Header().Set("Openstack-Auth-Receipt", challenge.Receipt.ID)
	// Insufficient methods is a receipt response, without the ordinary error
	// envelope, authentication challenge, or issued-token header.
	writeJSON(w, r, http.StatusUnauthorized, struct {
		Receipt             authReceiptBody `json:"receipt"`
		RequiredAuthMethods [][]string      `json:"required_auth_methods"`
	}{
		Receipt: authReceiptBody{
			Methods: challenge.Receipt.Methods,
			User: authReceiptUser{
				ID: challenge.User.ID, Name: challenge.User.Name,
				Domain: namedResource{ID: challenge.Domain.ID, Name: challenge.Domain.Name},
			},
			IssuedAt: tokenTime(challenge.Receipt.IssuedAt), ExpiresAt: tokenTime(challenge.Receipt.ExpiresAt),
		},
		RequiredAuthMethods: challenge.RequiredAuthMethods,
	})
}

func (h handler) writeUnsupportedAuthMethod(w http.ResponseWriter, r *http.Request, message string) {
	w.Header().Set("WWW-Authenticate", "Keystone uri=\""+h.endpointURL(r, identityPath)+"\"")
	writeJSON(w, r, http.StatusUnauthorized, map[string]any{
		"error": map[string]any{
			"code": http.StatusUnauthorized, "title": http.StatusText(http.StatusUnauthorized), "message": message,
			"identity": map[string]any{"methods": appidentity.DefaultAuthMethods()},
		},
	})
}
