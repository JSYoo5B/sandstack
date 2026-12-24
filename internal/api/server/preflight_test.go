package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPreflightRequestsAnswerWithoutAuthentication(t *testing.T) {
	instance := startServer(t, "")
	for _, path := range []string{
		computePath + "/servers", computePath + "/unknown", networkPath + "/v2.0/flavors",
		networkPath + "/v2.0/unknown", volumePath + "/volumes", identityPath + "/unknown",
	} {
		t.Run(path, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodOptions, path, "", nil)

			assert.Equal(t, http.StatusOK, status)
			assert.Empty(t, body)
		})
	}

	_, headers, _ := request(t, instance, http.MethodOptions, volumePath+"/unknown", "", nil)
	refused, _, _ := request(t, instance, http.MethodGet, computePath+"/servers", "", nil)

	assert.NotEmpty(t, headers.Get("X-Openstack-Request-Id"))
	assert.Equal(t, headers.Get("X-Openstack-Request-Id"), headers.Get("X-Compute-Request-Id"))
	assert.Equal(t, http.StatusUnauthorized, refused)
}
