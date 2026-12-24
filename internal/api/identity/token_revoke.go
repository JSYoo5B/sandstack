package identity

import "net/http"

func (h handler) revokeToken(w http.ResponseWriter, r *http.Request) {
	const action = "identity:revoke_token"
	request, ok := h.subjectRequest(w, r, action)
	if !ok {
		return
	}
	cascade := tokenQueryFlag(requestQuery(r).Get("cascade"), true)
	if err := h.service.RevokeToken(request, cascade); err != nil {
		h.writeTokenError(w, r, action, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
