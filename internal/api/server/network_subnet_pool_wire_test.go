package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	subnetPoolsPath   = networkPath + "/v2.0/subnetpools"
	addressScopesPath = networkPath + "/v2.0/address-scopes"
)

func neutronError(kind, message string) string {
	encoded, _ := json.Marshal(message)
	return `{"NeutronError":{"type":"` + kind + `","message":` + string(encoded) + `,"detail":""}}`
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/subnetpool.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/address_scope.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L227-L269
func TestSubnetPoolAndAddressScopePolicyRefusalsWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance)
	reader := imagePolicyToken(t, instance, tokenProjectID(t, owner), "reader")
	other := authenticateSecond(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	sharedPool := createPolicyNetworkResource(t, instance, subnetPoolsPath,
		`{"subnetpool":{"name":"shared","prefixes":["10.90.0.0/16"],"shared":true}}`, admin)
	sharedScope := createPolicyNetworkResource(t, instance, addressScopesPath,
		`{"address_scope":{"name":"shared","ip_version":4,"shared":true}}`, admin)
	privatePool := createPolicyNetworkResource(t, instance, subnetPoolsPath,
		`{"subnetpool":{"name":"private","prefixes":["10.91.0.0/16"]}}`, owner.Token())

	for _, test := range []struct {
		name, method, path, body, token, rule string
	}{
		{"reader creates pool", http.MethodPost, subnetPoolsPath,
			`{"subnetpool":{"name":"p","prefixes":["10.92.0.0/16"]}}`, reader, "rule:create_subnetpool"},
		{"member shares pool", http.MethodPost, subnetPoolsPath,
			`{"subnetpool":{"name":"p","prefixes":["10.92.0.0/16"],"shared":true}}`, owner.Token(),
			"(rule:create_subnetpool and rule:create_subnetpool:shared)"},
		{"member sets default", http.MethodPost, subnetPoolsPath,
			`{"subnetpool":{"name":"p","prefixes":["10.92.0.0/16"],"is_default":true}}`, owner.Token(),
			"(rule:create_subnetpool and rule:create_subnetpool:is_default)"},
		{"member updates default", http.MethodPut, subnetPoolsPath + "/" + privatePool,
			`{"subnetpool":{"is_default":false}}`, owner.Token(),
			"(rule:update_subnetpool and rule:update_subnetpool:is_default)"},
		{"other project updates shared pool", http.MethodPut, subnetPoolsPath + "/" + sharedPool,
			`{"subnetpool":{"name":"x"}}`, other, "rule:update_subnetpool"},
		{"other project adds prefixes", http.MethodPut, subnetPoolsPath + "/" + sharedPool + "/add_prefixes",
			`{"prefixes":["10.93.0.0/16"]}`, other, "rule:add_prefixes"},
		{"member shares scope", http.MethodPost, addressScopesPath,
			`{"address_scope":{"ip_version":4,"shared":true}}`, owner.Token(),
			"(rule:create_address_scope and rule:create_address_scope:shared)"},
		{"other project updates shared scope", http.MethodPut, addressScopesPath + "/" + sharedScope,
			`{"address_scope":{"name":"x"}}`, other, "rule:update_address_scope"},
		{"other project deletes shared scope", http.MethodDelete, addressScopesPath + "/" + sharedScope,
			"", other, "rule:delete_address_scope"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, test.method, test.path, test.body, test.token)

			assert.Equal(t, http.StatusForbidden, status)
			assert.JSONEq(t, neutronPolicyRefusal(test.rule), string(body))
		})
	}

	sharedStatus, shared := networkPolicySend(t, instance, http.MethodGet, subnetPoolsPath+"/"+sharedPool, "", other)
	hiddenStatus, hidden := networkPolicySend(t, instance, http.MethodGet, subnetPoolsPath+"/"+privatePool, "", other)
	listStatus, listed := networkPolicySend(t, instance, http.MethodGet, subnetPoolsPath, "", other)
	readerStatus, readerShown := networkPolicySend(t, instance, http.MethodGet,
		subnetPoolsPath+"/"+privatePool, "", reader)

	assert.Equal(t, http.StatusOK, sharedStatus, "%s", shared)
	assert.Equal(t, http.StatusNotFound, hiddenStatus)
	assert.JSONEq(t, neutronError("SubnetPoolNotFound", "Subnet pool "+privatePool+" could not be found."),
		string(hidden))
	assert.Equal(t, http.StatusOK, listStatus)
	assert.Contains(t, string(listed), sharedPool)
	assert.NotContains(t, string(listed), privatePool)
	assert.Equal(t, http.StatusOK, readerStatus, "%s", readerShown)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_common.py#L209-L228
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L1400-L1436
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/address_scope_db.py#L120-L136
func TestSubnetPoolViewsWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	scopeID := createPolicyNetworkResource(t, instance, addressScopesPath,
		`{"address_scope":{"name":"scope","ip_version":4}}`, token)
	status, created := networkPolicySend(t, instance, http.MethodPost, subnetPoolsPath,
		`{"subnetpool":{"name":"pool","prefixes":["10.94.0.0/16"],"default_prefixlen":24,`+
			`"address_scope_id":"`+scopeID+`"}}`, token)
	require.Equal(t, http.StatusCreated, status, "%s", created)
	var pool struct {
		SubnetPool map[string]json.RawMessage `json:"subnetpool"`
	}
	require.NoError(t, json.Unmarshal(created, &pool))
	var poolID string
	require.NoError(t, json.Unmarshal(pool.SubnetPool["id"], &poolID))
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"name":"pooled"}}`, token)

	subnetStatus, subnet := networkPolicySend(t, instance, http.MethodPost, networkPolicySubnetsPath,
		`{"subnet":{"network_id":"`+networkID+`","ip_version":4,"subnetpool_id":"`+poolID+`"}}`, token)
	_, network := networkPolicySend(t, instance, http.MethodGet, networksPath+"/"+networkID, "", token)
	updateStatus, updated := networkPolicySend(t, instance, http.MethodPut, subnetPoolsPath+"/"+poolID,
		`{"subnetpool":{"max_prefixlen":28}}`, token)
	_, scope := networkPolicySend(t, instance, http.MethodGet, addressScopesPath+"/"+scopeID, "", token)

	assert.JSONEq(t, `"24"`, string(pool.SubnetPool["default_prefixlen"]))
	assert.JSONEq(t, `"8"`, string(pool.SubnetPool["min_prefixlen"]))
	assert.JSONEq(t, `"32"`, string(pool.SubnetPool["max_prefixlen"]))
	assert.JSONEq(t, `null`, string(pool.SubnetPool["default_quota"]))
	assert.JSONEq(t, `0`, string(pool.SubnetPool["revision_number"]))
	assert.JSONEq(t, `[]`, string(pool.SubnetPool["tags"]))
	require.Equal(t, http.StatusCreated, subnetStatus, "%s", subnet)
	assert.Contains(t, string(subnet), `"subnetpool_id":"`+poolID+`"`)
	assert.Contains(t, string(subnet), `"cidr":"10.94.0.0/24"`)
	assert.Contains(t, string(network), `"ipv4_address_scope":"`+scopeID+`"`)
	assert.Contains(t, string(network), `"ipv6_address_scope":null`)
	require.Equal(t, http.StatusOK, updateStatus, "%s", updated)
	assert.Contains(t, string(updated), `"max_prefixlen":28`)
	assert.Contains(t, string(updated), `"default_prefixlen":24`)
	var shownScope struct {
		AddressScope map[string]json.RawMessage `json:"address_scope"`
	}
	require.NoError(t, json.Unmarshal(scope, &shownScope))
	assert.Len(t, shownScope.AddressScope, 6)
	assert.JSONEq(t, `false`, string(shownScope.AddressScope["shared"]))
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/exceptions/__init__.py#L704-L770
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/exceptions/address_scope.py
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/faults.py
func TestSubnetPoolNeutronErrorsWire(t *testing.T) {
	instance := startServer(t, "")
	clearNetworkDefaults(t, instance)
	token := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	scopeID := createPolicyNetworkResource(t, instance, addressScopesPath,
		`{"address_scope":{"ip_version":4}}`, token)
	sharedScopeID := createPolicyNetworkResource(t, instance, addressScopesPath,
		`{"address_scope":{"ip_version":4,"shared":true}}`, admin)
	poolID := createPolicyNetworkResource(t, instance, subnetPoolsPath,
		`{"subnetpool":{"name":"pool","prefixes":["10.95.0.0/24"],"default_prefixlen":26,"min_prefixlen":24,`+
			`"address_scope_id":"`+scopeID+`","default_quota":128}}`, token)
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"name":"pooled"}}`, token)
	subnetID := createPolicyNetworkResource(t, instance, networkPolicySubnetsPath,
		`{"subnet":{"network_id":"`+networkID+`","ip_version":4,"subnetpool_id":"`+poolID+`"}}`, token)
	subnetBody := func(extra string) string {
		return `{"subnet":{"network_id":"` + networkID + `","ip_version":4` + extra + `}}`
	}
	poolURL := subnetPoolsPath + "/" + poolID

	for _, test := range []struct {
		name, method, path, body, token string
		status                          int
		kind, message                   string
	}{
		{"missing name", http.MethodPost, subnetPoolsPath, `{"subnetpool":{"prefixes":["10.96.0.0/16"]}}`, token,
			http.StatusBadRequest, "HTTPBadRequest", "Failed to parse request. Required attribute 'name' not specified"},
		{"invalid prefix", http.MethodPost, subnetPoolsPath, `{"subnetpool":{"name":"p","prefixes":["10.96.0.1"]}}`,
			token, http.StatusBadRequest, "HTTPBadRequest",
			"Invalid input for prefixes. Reason: '10.96.0.1' is not a valid IP subnet."},
		{"empty prefixes", http.MethodPost, subnetPoolsPath, `{"subnetpool":{"name":"p","prefixes":[]}}`, token,
			http.StatusBadRequest, "EmptySubnetPoolPrefixList", "Empty subnet pool prefix list."},
		{"mixed families", http.MethodPost, subnetPoolsPath,
			`{"subnetpool":{"name":"p","prefixes":["10.96.0.0/16","2001:db8::/48"]}}`, token,
			http.StatusBadRequest, "PrefixVersionMismatch", "Cannot mix IPv4 and IPv6 prefixes in a subnet pool."},
		{"inverted bounds", http.MethodPost, subnetPoolsPath,
			`{"subnetpool":{"name":"p","prefixes":["10.96.0.0/16"],"min_prefixlen":28,"max_prefixlen":24}}`, token,
			http.StatusBadRequest, "IllegalSubnetPoolPrefixBounds",
			"Illegal prefix bounds: min_prefixlen=28, max_prefixlen=24."},
		{"scope prefix conflict", http.MethodPost, subnetPoolsPath,
			`{"subnetpool":{"name":"p","prefixes":["10.95.0.128/25"],"address_scope_id":"` + scopeID + `"}}`, token,
			http.StatusConflict, "AddressScopePrefixConflict",
			"Failed to associate address scope: subnetpools within an address scope must have unique prefixes."},
		{"read-only shared", http.MethodPut, poolURL, `{"subnetpool":{"shared":true}}`, token,
			http.StatusBadRequest, "HTTPBadRequest", "Cannot update read-only attribute shared"},
		{"shrinking prefixes", http.MethodPut, poolURL, `{"subnetpool":{"prefixes":["10.97.0.0/24"]}}`, token,
			http.StatusBadRequest, "IllegalSubnetPoolPrefixUpdate",
			"Illegal update to prefixes: Existing prefixes must be a subset of the new prefixes."},
		{"remove allocated prefix", http.MethodPut, poolURL + "/remove_prefixes", `{"prefixes":["10.95.0.0/24"]}`,
			token, http.StatusBadRequest, "IllegalSubnetPoolPrefixUpdate",
			"Illegal update to prefixes: One or more the prefixes to be removed is in use by a subnet."},
		{"empty prefix operation", http.MethodPut, poolURL + "/add_prefixes", `{"prefixes":[]}`, token,
			http.StatusBadRequest, "HTTPBadRequest", "Request body contains invalid data"},
		{"delete pool in use", http.MethodDelete, poolURL, "", token,
			http.StatusBadRequest, "SubnetPoolDeleteError",
			"Unable to delete subnet pool: Subnet pool has existing allocations."},
		{"delete scope in use", http.MethodDelete, addressScopesPath + "/" + scopeID, "", token,
			http.StatusConflict, "AddressScopeInUse", "Unable to complete operation on address scope " + scopeID +
				". There are one or more subnet pools in use on the address scope."},
		{"unshare scope", http.MethodPut, addressScopesPath + "/" + sharedScopeID,
			`{"address_scope":{"shared":false}}`, admin, http.StatusBadRequest, "AddressScopeUpdateError",
			"Unable to update address scope " + sharedScopeID + " : Shared address scope can't be unshared."},
		{"missing ip version", http.MethodPost, addressScopesPath, `{"address_scope":{"name":"s"}}`, token,
			http.StatusBadRequest, "HTTPBadRequest",
			"Failed to parse request. Required attribute 'ip_version' not specified"},
		{"invalid ip version", http.MethodPost, addressScopesPath, `{"address_scope":{"ip_version":5}}`, token,
			http.StatusBadRequest, "HTTPBadRequest", "Invalid input for ip_version. Reason: 5 is not in valid_values."},
		{"no default pool", http.MethodPost, networkPolicySubnetsPath, subnetBody(`,"use_default_subnetpool":true`),
			token, http.StatusBadRequest, "BadRequest", "Bad subnets request: No default subnetpool found for IPv4."},
		{"no cidr", http.MethodPost, networkPolicySubnetsPath, subnetBody(""), token, http.StatusBadRequest,
			"BadRequest", "Bad subnets request: a subnetpool must be specified in the absence of a cidr."},
		{"pool quota", http.MethodPost, networkPolicySubnetsPath,
			subnetBody(`,"subnetpool_id":"` + poolID + `","prefixlen":25`), token,
			http.StatusConflict, "SubnetPoolQuotaExceeded", "Per-project subnet pool prefix quota exceeded."},
		{"prefix too short", http.MethodPost, networkPolicySubnetsPath,
			subnetBody(`,"subnetpool_id":"` + poolID + `","prefixlen":16`), token, http.StatusBadRequest,
			"MinPrefixSubnetAllocationError",
			"Unable to allocate subnet with prefix length 16, minimum allowed prefix is 24."},
		{"mixed pool affinity", http.MethodPost, networkPolicySubnetsPath, subnetBody(`,"cidr":"10.98.0.0/24"`),
			token, http.StatusBadRequest, "NetworkSubnetPoolAffinityError",
			"Subnets hosted on the same network must be allocated from the same subnet pool."},
		{"unknown pool", http.MethodPost, networkPolicySubnetsPath,
			subnetBody(`,"subnetpool_id":"00000000-0000-4000-8000-0000000000aa"`), token, http.StatusNotFound,
			"SubnetPoolNotFound", "Subnet pool 00000000-0000-4000-8000-0000000000aa could not be found."},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, test.method, test.path, test.body, test.token)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, neutronError(test.kind, test.message), string(body))
		})
	}

	status, body := networkPolicySend(t, instance, http.MethodGet, networkPolicySubnetsPath+"/"+subnetID, "", token)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"cidr":"10.95.0.0/26"`)
}
