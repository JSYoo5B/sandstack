package identity

import "net/http"

func (h handler) revokeToken(w http.ResponseWriter, r *http.Request) {
	const action = "identity:revoke_token"
	caller, subject, ok := h.tokenSubject(w, r, action)
	if !ok {
		return
	}
	if err := h.service.RevokeToken(caller, subject, allowExpiredSubject(r)); err != nil {
		h.writeTokenError(w, r, subject, action, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
