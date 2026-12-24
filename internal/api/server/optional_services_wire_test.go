package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestOptionalServicesAnswerNotFoundWhileDisabledWire(t *testing.T) {
	instance := startServer(t, "")
	large := strings.Repeat("x", 114689)

	for _, path := range []string{
		"/load-balancer/", "/load-balancer/v2.0/lbaas/loadbalancers",
		"/dns/", "/dns/v2/zones",
		"/baremetal/", "/baremetal/v1/nodes",
		"/key-manager/", "/key-manager/v1/secrets",
		"/placement/", "/placement/resource_providers",
	} {
		t.Run(path, func(t *testing.T) {
			read, _, _ := request(t, instance, http.MethodGet, path, "", nil)
			create, _, _ := request(t, instance, http.MethodPost, path, large, nil)

			assert.Equal(t, http.StatusNotFound, read)
			assert.Equal(t, http.StatusNotFound, create)
		})
	}
}
