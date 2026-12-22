package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const addressGroupsPath = networkPath + "/v2.0/address-groups"

type addressGroupWireView struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	Addresses      []string `json:"addresses"`
	RevisionNumber int      `json:"revision_number"`
}

func decodeAddressGroup(t *testing.T, data []byte) addressGroupWireView {
	t.Helper()
	var body struct {
		Group addressGroupWireView `json:"address_group"`
	}
	require.NoError(t, json.Unmarshal(data, &body), "%s", data)
	return body.Group
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/address_group_db.py#L68-L172
func TestAddressGroupAddressesWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()

	createStatus, createBody := networkPolicySend(t, instance, http.MethodPost, addressGroupsPath,
		`{"address_group":{"name":"g","addresses":["10.0.1.7/24","10.0.1.0/24"]}}`, token)
	require.Equal(t, http.StatusCreated, createStatus, "%s", createBody)
	created := decodeAddressGroup(t, createBody)
	path := addressGroupsPath + "/" + created.ID
	addStatus, added := networkPolicySend(t, instance, http.MethodPut, path+"/add_addresses",
		`{"addresses":["192.168.0.1","2001:db8::/16"]}`, token)
	existStatus, exist := networkPolicySend(t, instance, http.MethodPut, path+"/add_addresses",
		`{"addresses":["10.0.1.9/24"]}`, token)
	absentStatus, absent := networkPolicySend(t, instance, http.MethodPut, path+"/remove_addresses",
		`{"addresses":["192.168.0.1/32","10.9.0.0/24"]}`, token)
	removeStatus, removed := networkPolicySend(t, instance, http.MethodPut, path+"/remove_addresses",
		`{"addresses":["192.168.0.1/32"]}`, token)
	fieldsStatus, fields := networkPolicySend(t, instance, http.MethodGet, path+"?fields=name", "", token)

	assert.Equal(t, []string{"10.0.1.0/24"}, created.Addresses)
	assert.Equal(t, 1, created.RevisionNumber)
	require.Equal(t, http.StatusOK, addStatus, "%s", added)
	assert.Equal(t, []string{"10.0.1.0/24", "192.168.0.1/32", "2001::/16"},
		decodeAddressGroup(t, added).Addresses)
	assert.Equal(t, http.StatusBadRequest, existStatus)
	assert.JSONEq(t, neutronError("AddressesAlreadyExist",
		"Addresses ['10.0.1.0/24'] already exist in the address group "+created.ID+"."), string(exist))
	assert.Equal(t, http.StatusNotFound, absentStatus)
	assert.JSONEq(t, neutronError("AddressesNotFound",
		"Addresses ['10.9.0.0/24'] not found in the address group "+created.ID+"."), string(absent))
	require.Equal(t, http.StatusOK, removeStatus, "%s", removed)
	assert.Equal(t, []string{"10.0.1.0/24", "2001::/16"}, decodeAddressGroup(t, removed).Addresses)
	assert.Equal(t, http.StatusOK, fieldsStatus)
	assert.JSONEq(t, `{"address_group":{"name":"g"}}`, string(fields))
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/address_group.py#L27-L69
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/controllers/resource.py#L231-L244
func TestAddressGroupRequestErrorsWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	id := createPolicyNetworkResource(t, instance, addressGroupsPath, `{"address_group":{}}`, token)
	path := addressGroupsPath + "/" + id
	missing := "00000000-0000-0000-0000-000000000000"
	internal := neutronError("HTTPInternalServerError",
		"Request Failed: internal server error while processing your request.")

	for _, test := range []struct {
		name, method, path, body string
		status                   int
		expected                 string
	}{
		{"shared on create", http.MethodPost, addressGroupsPath, `{"address_group":{"shared":true}}`,
			http.StatusBadRequest, neutronError("HTTPBadRequest", "Attribute 'shared' not allowed in POST")},
		{"address without length", http.MethodPost, addressGroupsPath,
			`{"address_group":{"addresses":["10.0.0.1"]}}`, http.StatusBadRequest,
			neutronError("HTTPBadRequest",
				"Invalid input for addresses. Reason: '10.0.0.1' is not a valid IP subnet.")},
		{"long description", http.MethodPut, path,
			`{"address_group":{"description":"` + strings.Repeat("d", 1025) + `"}}`, http.StatusBadRequest,
			neutronError("HTTPBadRequest", "Invalid input for description. Reason: '"+
				strings.Repeat("d", 1025)+"' exceeds maximum length of 1024.")},
		{"update addresses", http.MethodPut, path, `{"address_group":{"addresses":[]}}`, http.StatusBadRequest,
			neutronError("HTTPBadRequest", "Cannot update read-only attribute addresses")},
		{"invalid address", http.MethodPut, path + "/add_addresses", `{"addresses":["123456"]}`,
			http.StatusBadRequest, neutronError("AddrFormatError", "invalid IPNetwork 123456")},
		{"no action body", http.MethodPut, path + "/add_addresses", "", http.StatusInternalServerError, internal},
		{"no addresses", http.MethodPut, path + "/remove_addresses", `{}`,
			http.StatusInternalServerError, internal},
		{"missing group action", http.MethodPut, addressGroupsPath + "/" + missing + "/add_addresses", `{}`,
			http.StatusNotFound,
			neutronError("AddressGroupNotFound", "Address group "+missing+" could not be found.")},
		{"filter", http.MethodGet, addressGroupsPath + "?shared=true", "", http.StatusBadRequest,
			neutronError("HTTPBadRequest", "['shared'] is invalid attribute for filtering")},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, test.method, test.path, test.body, token)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, test.expected, string(body))
		})
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/address_group.py
func TestAddressGroupOwnershipAndPolicyWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance)
	reader := imagePolicyToken(t, instance, tokenProjectID(t, owner), "reader")
	other := authenticateSecond(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	id := createPolicyNetworkResource(t, instance, addressGroupsPath,
		`{"address_group":{"name":"private"}}`, owner.Token())
	path := addressGroupsPath + "/" + id

	createStatus, create := networkPolicySend(t, instance, http.MethodPost, addressGroupsPath,
		`{"address_group":{}}`, reader)
	addStatus, add := networkPolicySend(t, instance, http.MethodPut, path+"/add_addresses",
		`{"addresses":["10.0.0.0/24"]}`, reader)
	hiddenStatus, hidden := networkPolicySend(t, instance, http.MethodDelete, path, "", other)
	listStatus, listed := networkPolicySend(t, instance, http.MethodGet, addressGroupsPath, "", other)
	adminStatus, adminAdded := networkPolicySend(t, instance, http.MethodPut, path+"/add_addresses",
		`{"addresses":["10.0.0.0/24"]}`, admin)
	deleteStatus, _ := networkPolicySend(t, instance, http.MethodDelete, path, "", owner.Token())

	assert.Equal(t, http.StatusForbidden, createStatus)
	assert.JSONEq(t, neutronPolicyRefusal("rule:create_address_group"), string(create))
	assert.Equal(t, http.StatusForbidden, addStatus)
	assert.JSONEq(t, neutronPolicyRefusal("rule:add_addresses"), string(add))
	assert.Equal(t, http.StatusNotFound, hiddenStatus)
	assert.JSONEq(t, neutronError("AddressGroupNotFound", "Address group "+id+" could not be found."),
		string(hidden))
	assert.Equal(t, http.StatusOK, listStatus)
	assert.JSONEq(t, `{"address_groups":[]}`, string(listed))
	assert.Equal(t, http.StatusOK, adminStatus, "%s", adminAdded)
	assert.Equal(t, http.StatusNoContent, deleteStatus)
}
