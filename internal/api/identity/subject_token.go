package identity

import (
	"net/http"
	"strings"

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

// subjectToken returns nil without the header. Flask reads one environ value,
// and the WSGI server joins a repeated header with commas before that.
// https://github.com/pallets/werkzeug/blob/6604c3b8784ecc7cf5ac0b7412d916989b4c7d45/src/werkzeug/serving.py
func subjectToken(r *http.Request) *string {
	values := r.Header.Values("X-Subject-Token")
	if len(values) == 0 {
		return nil
	}
	subject := strings.Join(values, ",")
	return &subject
}

func (h handler) acceptSubject(w http.ResponseWriter, r *http.Request, check appidentity.SubjectCheck) bool {
	subject := subjectToken(r)
	if subject == nil {
		return true
	}
	err := h.service.CheckSubjectToken(appidentity.SubjectTokenRequest{
		Caller:       authToken(r),
		Subject:      subject,
		AllowExpired: allowExpiredSubject(r),
		AccessRules:  r.Header.Get("OpenStack-Identity-Access-Rules"),
	}, check)
	if err != nil {
		h.writeTokenError(w, r, "", err)
		return false
	}
	return true
}
