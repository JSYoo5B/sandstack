package identity

import "net/http"

func (h handler) revokeToken(w http.ResponseWriter, r *http.Request) {
	const action = "identity:revoke_token"
	caller, subject, ok := h.tokenSubject(w, r, action)
	if !ok {
		return
	}
	cascade := tokenQueryFlag(r.URL.Query().Get("cascade"), true)
	if err := h.service.RevokeTokenWithCascade(caller, subject, allowExpiredSubject(r), cascade); err != nil {
		h.writeTokenError(w, r, subject, action, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
