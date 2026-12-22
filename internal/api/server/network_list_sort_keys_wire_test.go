package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L222-L254
func TestNeutronListsApplySeveralSortKeysWire(t *testing.T) {
	wire := newNeutronWire(t)
	for _, body := range []string{
		`{"address_scope":{"name":"a","ip_version":4}}`,
		`{"address_scope":{"name":"b","ip_version":6}}`,
		`{"address_scope":{"name":"c","ip_version":4}}`,
	} {
		wire.object(http.MethodPost, "/network/v2.0/address-scopes", body, http.StatusCreated, "address_scope")
	}

	status, body := wire.call(http.MethodGet,
		"/network/v2.0/address-scopes?sort_key=ip_version&sort_dir=desc&sort_key=name&sort_dir=desc", "")

	require.Equal(t, http.StatusOK, status, "%s", body)
	var response struct {
		Scopes []struct{ Name string } `json:"address_scopes"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	assert.Equal(t, []struct{ Name string }{{"b"}, {"c"}, {"a"}}, response.Scopes)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L222-L254
func TestNeutronListsRefuseInvalidSortPairsWire(t *testing.T) {
	wire := newNeutronWire(t)
	for _, test := range []struct{ path, message string }{
		{"subnetpools?sort_key=name", "The number of sort_keys and sort_dirs must be same"},
		{"rbac-policies?sort_key=id&sort_dir=asc", "['id'] is invalid attribute for sort_keys"},
		{"security-group-rules?sort_key=description&sort_dir=asc", "['description'] is invalid attribute for sort_keys"},
		{"trunks?sort_key=name&sort_dir=up", "['up'] is invalid value for sort_dirs, valid value is 'asc' and 'desc'"},
	} {
		status, body := wire.call(http.MethodGet, "/network/v2.0/"+test.path, "")

		assert.Equal(t, http.StatusBadRequest, status, test.path)
		assert.JSONEq(t, neutronError("HTTPBadRequest", test.message), string(body), test.path)
	}
}
