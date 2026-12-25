package server_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L3404-L3406
func TestComputeMigrationHiddenFilterWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	resizeFixtureServer(t, instance, member)

	for _, version := range []string{"2.1", "2.59"} {
		assert.Len(t, migrationFields(t, instance, admin, version, "/os-migrations?hidden=0"), 1, version)
		assert.Empty(t, migrationFields(t, instance, admin, version, "/os-migrations?hidden=1"), version)
	}
	status, _, body := computeVersionCall(t, instance, admin, "2.59", http.MethodGet,
		"/os-migrations?hidden=1&marker=missing", "")
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
}

// An escape that needs a character outside addresses matches nothing in every
// database that Neutron supports.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L2646-L2657
func TestAddressFiltersAcceptEscapesThatMatchNoAddressWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)

	for _, field := range []string{"ip", "ip6"} {
		query := url.Values{field: {`10\.20\.0\.\d+`}}.Encode()
		status, _, body := computeVersionCall(t, instance, member, "2.5", http.MethodGet, "/servers?"+query, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.Empty(t, listedIDs(t, body, "servers"), field)
	}
	query := url.Values{"fixed_ips": {`ip_address_substr=^10\.`}}.Encode()
	status, _, body := request(t, instance, http.MethodGet, portsPath+"?"+query, "",
		map[string]string{"X-Auth-Token": member})
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Empty(t, listedIDs(t, body, "ports"))
}
