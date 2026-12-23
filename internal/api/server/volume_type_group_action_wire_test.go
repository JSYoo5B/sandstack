package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/openstack/wsgi.py#L565-L579
func TestVolumeTypeAndGroupActionPeekWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	project := volumePath + "/" + f.adminProject
	const (
		noAction = `{"badRequest":{"code":400,"message":"There is no such action: None. ` +
			`Verify the request body and Content-Type header and try again."}}`
		malformed = `{"badRequest":{"code":400,"message":"Malformed request body"}}`
		notFound  = `{"itemNotFound":{"code":404,"message":"The resource could not be found."}}`
	)

	for _, path := range []string{
		"/types/missing/action", "/groups/missing/action", "/groups/action", "/group_snapshots/missing/action",
	} {
		for _, test := range []struct {
			body, expected string
			status         int
		}{
			{"", noAction, http.StatusBadRequest},
			{`{"delete":{},"extra":{}}`, malformed, http.StatusBadRequest},
			{`[1]`, notFound, http.StatusNotFound},
		} {
			status, _, body := request(t, f.instance, http.MethodPost, project+path, test.body, map[string]string{
				"X-Auth-Token":          f.admin["X-Auth-Token"],
				"OpenStack-API-Version": "volume 3.70",
				"Content-Type":          "application/json",
			})

			assert.Equal(t, test.status, status, "%s %s", path, test.body)
			assert.JSONEq(t, test.expected, string(body), "%s %s", path, test.body)
		}
	}
}
