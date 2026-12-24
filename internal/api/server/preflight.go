package server

import (
	"bytes"
	"maps"
	"net/http"
	"strings"

	apicompute "github.com/JSYoo5B/sandstack/internal/api/compute"
	apinetwork "github.com/JSYoo5B/sandstack/internal/api/network"
	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
)

type preflightAnswer struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (r *preflightAnswer) Header() http.Header { return r.header }

func (r *preflightAnswer) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}

func (r *preflightAnswer) Write(data []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	return r.body.Write(data)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/etc/nova/api-paste.ini#L31-L37
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/etc/neutron/api-paste.ini#L7-L15
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/etc/cinder/api-paste.ini#L11-L16
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/core.py#L37-L44
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/app.py#L88-L134
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/etc/designate/api-paste.ini
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/app.py
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/etc/barbican/barbican-api-paste.ini#L7-L17
func answerPreflight(identityPath string, next http.Handler, more ...string) http.Handler {
	volumePath := mountPath(apivolume.Path)
	mounts := append([]string{identityPath, mountPath(apicompute.Path), apinetwork.CatalogPath, volumePath}, more...)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		under := func(mount string) bool {
			return r.URL.Path == mount || strings.HasPrefix(r.URL.Path, mount+"/")
		}
		mounted := false
		for _, mount := range mounts {
			mounted = mounted || under(mount)
		}
		if r.Method != http.MethodOptions || !mounted {
			next.ServeHTTP(w, r)
			return
		}
		held := &preflightAnswer{header: http.Header{}}
		next.ServeHTTP(held, r)
		held.WriteHeader(http.StatusOK)
		if held.status >= 200 && held.status < 300 {
			maps.Copy(w.Header(), held.header)
			w.WriteHeader(held.status)
			_, _ = w.Write(held.body.Bytes())
			return
		}
		if under(volumePath) {
			id := held.header.Get("X-Openstack-Request-Id")
			if id == "" {
				id = openstackRequestID()
			}
			w.Header().Set("X-Openstack-Request-Id", id)
			w.Header().Set("X-Compute-Request-Id", id)
		}
		w.WriteHeader(http.StatusOK)
	})
}
