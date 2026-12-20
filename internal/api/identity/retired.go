package identity

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

const (
	pkiRemovedMessage = "This API is no longer available due to the removal of support for PKI tokens."
	forbiddenMessage  = "You are not authorized to perform the requested action."
)

func registerRetiredPKI(router chi.Router, h handler) {
	getAndHead(router, identityPath+"/auth/tokens/OS-PKI/revoked", h.listPKIRevokedTokens)
	getAndHead(router, identityPath+"/OS-SIMPLE-CERT/ca", h.getRetiredPKICertificates)
	getAndHead(router, identityPath+"/OS-SIMPLE-CERT/certificates", h.getRetiredPKICertificates)
}

func (h handler) listPKIRevokedTokens(w http.ResponseWriter, r *http.Request) {
	h.writeError(w, r, http.StatusForbidden, forbiddenMessage)
}

func (h handler) getRetiredPKICertificates(w http.ResponseWriter, r *http.Request) {
	h.writeError(w, r, http.StatusGone, pkiRemovedMessage)
}
