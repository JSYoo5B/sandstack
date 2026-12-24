package identity

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

func withSubjectCheck(register func(chi.Router, handler)) func(chi.Router, handler) {
	return func(router chi.Router, h handler) {
		register(router.With(h.checkSubject(appidentity.SubjectAlways)), h)
	}
}

func (h handler) checkSubject(check appidentity.SubjectCheck) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if h.acceptSubject(w, r, check) {
				next.ServeHTTP(w, r)
			}
		})
	}
}

func (h handler) acceptSubject(w http.ResponseWriter, r *http.Request, check appidentity.SubjectCheck) bool {
	subjects := r.Header.Values("X-Subject-Token")
	if len(subjects) == 0 {
		return true
	}
	err := h.service.CheckSubjectToken(appidentity.SubjectTokenRequest{
		Caller:       authToken(r),
		Subject:      &subjects[0],
		AllowExpired: allowExpiredSubject(r),
		AccessRules:  r.Header.Get("OpenStack-Identity-Access-Rules"),
	}, check)
	if err != nil {
		h.writeTokenError(w, r, "", err)
		return false
	}
	return true
}
