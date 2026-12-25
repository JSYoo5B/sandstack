// Package authtoken applies keystonemiddleware's auth_token checks to every service.
package authtoken

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

type Service struct {
	Type  string
	Mount string
	// Anonymous version documents are served outside the auth_token pipeline.
	VersionsAreAnonymous bool
	// TrimsSlashes is set when the service drops trailing slashes from the path
	// before auth_token sees it.
	TrimsSlashes    bool
	AnonymousPaths  []string
	GuardedPrefixes []string
	Refuse          http.HandlerFunc
}

func (s Service) guards(path string) bool {
	rest, mounted := strings.CutPrefix(path, s.Mount)
	if !mounted || (rest != "" && rest[0] != '/') || slices.Contains(s.AnonymousPaths, rest) {
		return false
	}
	if len(s.GuardedPrefixes) > 0 {
		return slices.ContainsFunc(s.GuardedPrefixes, func(prefix string) bool {
			return strings.HasPrefix(rest, prefix)
		})
	}
	return !s.VersionsAreAnonymous || (strings.HasPrefix(rest, "/v") && rest != "/versions")
}

func Middleware(
	authorize func(appidentity.ServiceRequest) (appidentity.ServiceAuthorization, error), services ...Service,
) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path := requestPath(r)
			for _, service := range services {
				if !service.guards(path) {
					continue
				}
				if service.TrimsSlashes {
					path = strings.TrimRight(path, "/")
				}
				r = withStorageToken(joinRepeated(r, "X-Auth-Token", "X-Storage-Token", "X-Service-Token"))
				authorized, err := authorize(appidentity.ServiceRequest{
					Token:        r.Header.Get("X-Auth-Token"),
					ServiceToken: r.Header.Get("X-Service-Token"),
					ServiceType:  service.Type,
					Method:       r.Method,
					Path:         quotePath(path),
				})
				if err != nil {
					service.Refuse(w, r)
					return
				}
				if authorized.Token != r.Header.Get("X-Auth-Token") {
					r = withToken(r, authorized.Token)
				}
				if len(authorized.ServiceRoles) > 0 {
					r = withServiceRoles(r, authorized.ServiceRoles)
				}
				break
			}
			next.ServeHTTP(w, r)
		})
	}
}

func withToken(r *http.Request, token string) *http.Request {
	replaced := r.Clone(r.Context())
	replaced.Header.Set("X-Auth-Token", token)
	return replaced
}

// withStorageToken reads X-Storage-Token in the absence of X-Auth-Token.
// https://github.com/openstack/keystonemiddleware/blob/284b2e41f076bba1c776de4cc86d79d223bca824/keystonemiddleware/auth_token/_request.py#L134-L139
func withStorageToken(r *http.Request) *http.Request {
	token := r.Header.Get("X-Storage-Token")
	if token == "" || len(r.Header.Values("X-Auth-Token")) > 0 {
		return r
	}
	return withToken(r, token)
}

func joinRepeated(r *http.Request, names ...string) *http.Request {
	for _, name := range names {
		if values := r.Header.Values(name); len(values) > 1 {
			r = r.Clone(r.Context())
			r.Header.Set(name, strings.Join(values, ","))
		}
	}
	return r
}

// requestPath is the path as received, before any routing rewrite.
func requestPath(r *http.Request) string {
	if received, err := url.ParseRequestURI(r.RequestURI); err == nil {
		return received.Path
	}
	return r.URL.Path
}

// quotePath encodes a path the way WebOb's Request.path does.
func quotePath(path string) string {
	const safe = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.-~/!$&'()*+,;=:@"
	const digits = "0123456789ABCDEF"
	var quoted strings.Builder
	for _, value := range []byte(path) {
		if strings.IndexByte(safe, value) >= 0 {
			quoted.WriteByte(value)
			continue
		}
		quoted.Write([]byte{'%', digits[value>>4], digits[value&0x0f]})
	}
	return quoted.String()
}
