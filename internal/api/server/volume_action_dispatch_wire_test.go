package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/openstack/wsgi.py#L565-L579
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L256-L270
func TestVolumeActionDispatchWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	project := volumePath + "/" + volumeProjectID(t, provider)
	const (
		noAction = `{"badRequest":{"code":400,"message":"There is no such action: None. ` +
			`Verify the request body and Content-Type header and try again."}}`
		malformed   = `{"badRequest":{"code":400,"message":"Malformed request body"}}`
		unsupported = `{"badMediaType":{"code":415,"message":"Unsupported Content-Type"}}`
		notFound    = `{"itemNotFound":{"code":404,"message":"The resource could not be found."}}`
	)

	for _, resource := range []string{"volumes/" + fixtureVolumeID, "snapshots/missing", "backups/missing"} {
		for _, test := range []struct {
			body, mediaType, expected string
			status                    int
		}{
			{"", "application/json", noAction, http.StatusBadRequest},
			{`{"os-reserve":null}`, "", unsupported, http.StatusUnsupportedMediaType},
			{`{}`, "application/json", malformed, http.StatusBadRequest},
			{`{`, "application/json", malformed, http.StatusBadRequest},
			{`[1]`, "application/json", notFound, http.StatusNotFound},
			{`null`, "application/json", notFound, http.StatusNotFound},
		} {
			headers := map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": test.mediaType}

			status, _, body := request(t, instance, http.MethodPost, project+"/"+resource+"/action", test.body, headers)

			assert.Equal(t, test.status, status, "%s %s", resource, test.body)
			assert.JSONEq(t, test.expected, string(body), "%s %s", resource, test.body)
		}
	}
}
