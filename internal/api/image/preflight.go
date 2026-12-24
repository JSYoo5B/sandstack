package image

import (
	"net/http"
	"strings"
)

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/etc/glance-api-paste.ini#L37-L44
func AnswerPreflight(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, mounted := strings.CutPrefix(r.URL.Path, CatalogPath+"/")
		mounted = mounted || r.URL.Path == CatalogPath
		segment, _, _ := strings.Cut(rest, "/")
		if r.Method != http.MethodOptions || !mounted || segment == "versions" {
			next.ServeHTTP(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
}
