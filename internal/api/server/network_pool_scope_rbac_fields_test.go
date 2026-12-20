package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L290-L345
func TestNeutronAddressScopeFieldsSelectRequestedAttributes(t *testing.T) {
	wire := newNeutronWire(t)
	created := wire.object(http.MethodPost, addressScopesPath,
		`{"address_scope":{"name":"fields-scope","ip_version":4}}`, http.StatusCreated, "address_scope")
	id := created["id"].(string)

	status, body := wire.call(http.MethodGet,
		addressScopesPath+"?name=fields-scope&fields=id&fields=name&fields=unknown&fields=", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"address_scopes":[{"id":"`+id+`","name":"fields-scope"}]}`, string(body))

	status, body = wire.call(http.MethodGet, addressScopesPath+"/"+id+"?fields=ip_version&fields=name", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"address_scope":{"ip_version":4,"name":"fields-scope"}}`, string(body))

	status, _ = wire.call(http.MethodGet, addressScopesPath+"/"+id+"?name=x", "")
	assert.Equal(t, http.StatusBadRequest, status)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L290-L345
func TestNeutronSubnetPoolFieldsSelectRequestedAttributes(t *testing.T) {
	wire := newNeutronWire(t)
	created := wire.object(http.MethodPost, subnetPoolsPath,
		`{"subnetpool":{"name":"fields-pool","prefixes":["10.95.0.0/16"],"default_prefixlen":24}}`,
		http.StatusCreated, "subnetpool")
	id := created["id"].(string)

	status, body := wire.call(http.MethodGet,
		subnetPoolsPath+"?name=fields-pool&fields=id&fields=name&fields=unknown&fields=", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"subnetpools":[{"id":"`+id+`","name":"fields-pool"}]}`, string(body))

	status, body = wire.call(http.MethodGet, subnetPoolsPath+"/"+id+"?fields=prefixes&fields=name", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"subnetpool":{"prefixes":["10.95.0.0/16"],"name":"fields-pool"}}`, string(body))

	status, _ = wire.call(http.MethodGet, subnetPoolsPath+"/"+id+"?name=x", "")
	assert.Equal(t, http.StatusBadRequest, status)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L290-L345
func TestNeutronRBACPolicyFieldsSelectRequestedAttributes(t *testing.T) {
	f := newRBACWireFixture(t)
	var created struct {
		RBACPolicy struct {
			ID string `json:"id"`
		} `json:"rbac_policy"`
	}
	require.NoError(t, json.Unmarshal(f.send(http.MethodPost, rbacPoliciesPath, f.sharePayload(f.targetProject),
		f.owner, http.StatusCreated), &created))
	id := created.RBACPolicy.ID

	body := f.send(http.MethodGet, rbacPoliciesPath+"?fields=id&fields=action&fields=unknown&fields=",
		"", f.owner, http.StatusOK)
	assert.JSONEq(t, `{"rbac_policies":[{"id":"`+id+`","action":"access_as_shared"}]}`, string(body))

	body = f.send(http.MethodGet, rbacPoliciesPath+"/"+id+"?fields=object_type&fields=action",
		"", f.owner, http.StatusOK)
	assert.JSONEq(t, `{"rbac_policy":{"object_type":"network","action":"access_as_shared"}}`, string(body))

	f.send(http.MethodGet, rbacPoliciesPath+"/"+id+"?action=x", "", f.owner, http.StatusBadRequest)
	f.send(http.MethodGet, rbacPoliciesPath+"?sort_key=id", "", f.owner, http.StatusBadRequest)
}
