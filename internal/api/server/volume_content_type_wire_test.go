package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/openstack/wsgi.py#L256-L270
func TestVolumeRequestMediaTypeWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	project := volumePath + "/" + volumeProjectID(t, provider)
	detail := project + "/volumes/" + fixtureVolumeID
	send := func(method, path, body, mediaType string) (int, string) {
		status, _, response := request(t, instance, method, path, body, map[string]string{
			"X-Auth-Token": provider.Token(),
			"Content-Type": mediaType,
		})

		return status, string(response)
	}
	const unsupported = `{"badMediaType":{"code":415,"message":"Unsupported Content-Type"}}`

	for _, route := range []struct{ method, path, body string }{
		{http.MethodPost, project + "/volumes", `{"volume":{"size":1}}`},
		{http.MethodPut, detail, `{"volume":{"name":"renamed"}}`},
		{http.MethodPost, detail + "/metadata", `{"metadata":{"a":"b"}}`},
		{http.MethodPost, detail + "/action", `{"os-reserve":null}`},
	} {
		status, body := send(route.method, route.path, route.body, "text/plain")

		assert.Equal(t, http.StatusUnsupportedMediaType, status, route.path)
		assert.JSONEq(t, unsupported, body, route.path)
	}

	status, body := send(http.MethodPut, detail, `{"volume":{"name":"renamed"}}`,
		"application/vnd.openstack.volume+json")

	assert.Equal(t, http.StatusOK, status, body)
}
