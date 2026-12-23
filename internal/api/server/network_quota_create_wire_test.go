package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNeutronQuotaCreateIsNotImplemented(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).TokenID}

	status, _, body := request(t, instance, http.MethodPost, "/network/v2.0/quotas", `{"quota":{}}`, auth)

	assert.Equal(t, http.StatusNotImplemented, status)
	assert.JSONEq(t, neutronError("HTTPNotImplemented", "POST requests are not supported on this resource."),
		string(body))
}
