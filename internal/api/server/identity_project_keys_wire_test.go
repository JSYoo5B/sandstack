package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/projects.py#L200-L228
func TestIdentityProjectCreateNormalizesAttributeNames(t *testing.T) {
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false).TokenID

	status, _, body := request(t, instance, http.MethodPost, "/identity/v3/projects",
		`{"project":{"name":"keys","cost-center:id":"a"}}`,
		map[string]string{"X-Auth-Token": admin})

	require.Equal(t, http.StatusCreated, status, string(body))
	assert.Contains(t, string(body), `"cost_center_id":"a"`)
}
