package authtoken

import (
	"context"
	"net/http"
)

type serviceRolesKey struct{}

// ServiceRoles returns the roles of a request's service token. Middleware
// refuses a token without the service role or passes the request on without
// its roles, so any role here means that a service sent the request.
func ServiceRoles(r *http.Request) []string {
	roles, _ := r.Context().Value(serviceRolesKey{}).([]string)
	return roles
}

func withServiceRoles(r *http.Request, roles []string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), serviceRolesKey{}, roles))
}
