package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_fip_pools_db.py
func TestFloatingIPPoolWire(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}

	status, headers, body := request(t, instance, http.MethodGet, networkPath+"/v2.0/floatingip_pools", "", auth)
	anonymous, _, _ := request(t, instance, http.MethodGet, networkPath+"/v2.0/floatingip_pools", "", nil)

	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	var listed struct {
		Pools []map[string]string `json:"floatingip_pools"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	require.Len(t, listed.Pools, 1)
	for _, key := range []string{"subnet_id", "subnet_name", "network_id", "cidr", "project_id", "tenant_id"} {
		assert.Contains(t, listed.Pools[0], key)
	}
	assert.Equal(t, http.StatusUnauthorized, anonymous)
}
