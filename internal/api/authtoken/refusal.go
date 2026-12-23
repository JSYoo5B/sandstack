package authtoken

import (
	"io"
	"net/http"
)

const refusalBody = `{"error": {"code": 401, "title": "Unauthorized", ` +
	`"message": "The request you have made requires authentication."}}`

// Challenge is the WWW-Authenticate value auth_token adds to a 401.
func Challenge(identityURL string) string {
	return `Keystone uri="` + identityURL + `"`
}

func Refuse(identityURL func(*http.Request) string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		WriteRefusal(w, Challenge(identityURL(r)))
	}
}

// WriteRefusal writes auth_token's 401 with the given challenge.
func WriteRefusal(w http.ResponseWriter, challenge string) {
	w.Header().Set("WWW-Authenticate", challenge)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = io.WriteString(w, refusalBody)
}
