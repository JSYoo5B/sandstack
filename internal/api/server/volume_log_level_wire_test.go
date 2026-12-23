package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/services.py#L168-L208
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/utils.py#L789-L806
func TestSetLogLevelByAdminWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	path := volumePath + "/" + f.adminProject + "/os-services/set-log"
	headers := map[string]string{
		"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.32",
	}

	for _, body := range []string{
		`{"level":"debug"}`,
		`{"binary":"*","server":null,"prefix":"cinder","level":"INFO"}`,
		`{"binary":"cinder-api","level":"error"}`,
		`{"binary":"cinder-volume"}`,
		`{"binary":"cinder-backup","server":"elsewhere"}`,
	} {
		data := f.send(t, http.MethodPut, path, body, headers, http.StatusAccepted)

		assert.Empty(t, data, body)
	}
	for _, body := range []string{`{}`, `{"binary":""}`, `{"binary":"*"}`, `{"binary":"cinder-api"}`} {
		data := f.send(t, http.MethodPut, path, body, headers, http.StatusBadRequest)

		assert.JSONEq(t, cinderBadRequest("Invalid input received:  is not a valid log level."), string(data), body)
	}
}
