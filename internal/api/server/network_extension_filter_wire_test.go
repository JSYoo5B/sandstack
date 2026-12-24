package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L284-L301
func TestNeutronExtensionCollectionFiltersWire(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}

	for _, collection := range []string{"flavors", "service_profiles", "service-providers"} {
		status, _, body := request(t, instance, http.MethodGet, "/network/v2.0/"+collection+"?bogus=1", "", auth)

		assert.Equal(t, http.StatusBadRequest, status, collection)
		assert.JSONEq(t, neutronErrorBody("HTTPBadRequest", "['bogus'] is invalid attribute for filtering"),
			string(body), collection)
	}
}
