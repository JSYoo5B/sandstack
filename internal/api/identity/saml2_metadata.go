package identity

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

func registerSAML2Metadata(router chi.Router, h handler) {
	getAndHead(router, identityPath+"/OS-FEDERATION/saml2/metadata", h.getSAML2Metadata)
}

func (h handler) getSAML2Metadata(w http.ResponseWriter, r *http.Request) {
	h.writeError(w, r, http.StatusInternalServerError, unexpectedMessage)
}
