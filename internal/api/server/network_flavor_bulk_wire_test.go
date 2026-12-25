package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L402-L436
func TestFlavorBulkAssociationWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	flavor := createPolicyNetworkResource(t, instance, flavorsPath, `{"flavor":{"service_type":"QOS"}}`, admin)
	profile := func() string {
		return createPolicyNetworkResource(t, instance, serviceProfilesPath,
			`{"service_profile":{"metainfo":"m"}}`, admin)
	}
	first, second, third := profile(), profile(), profile()
	path := flavorsPath + "/" + flavor + "/service_profiles"
	post := func(body string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPost, path, body, admin)
	}

	status, body := post(`{"service_profiles":[{"id":"` + first + `"},{"service_profile":{"id":"` + second + `"}}]}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	assert.JSONEq(t, `{"service_profiles":[{"id":"`+flavor+`"},{"id":"`+flavor+`"}]}`, string(body))

	invalidStatus, _ := post(`{"service_profiles":[{"id":"` + third + `"},{"id":"x"}]}`)
	emptyStatus, empty := post(`{"service_profiles":[]}`)
	unboundStatus, _ := networkPolicySend(t, instance, http.MethodGet, path+"/"+third, "", admin)
	conflictStatus, conflict := post(`{"service_profiles":[{"id":"` + third + `"},{"id":"` + first + `"}]}`)
	keptStatus, _ := networkPolicySend(t, instance, http.MethodGet, path+"/"+third, "", admin)

	assert.Equal(t, http.StatusBadRequest, invalidStatus)
	assert.Equal(t, http.StatusBadRequest, emptyStatus)
	assert.JSONEq(t, neutronError("HTTPBadRequest", "Resources required"), string(empty))
	assert.Equal(t, http.StatusNotFound, unboundStatus)
	assert.Equal(t, http.StatusConflict, conflictStatus, "%s", conflict)
	assert.Equal(t, http.StatusOK, keptStatus)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/flavors_db.py#L171-L204
func TestServiceProfileUnstorableValueOrderWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	const driver = "neutron.services.ovn_l3.service_providers.ovn.OvnDriver"
	flavor := createPolicyNetworkResource(t, instance, flavorsPath, `{"flavor":{"service_type":"QOS"}}`, admin)
	bound := createPolicyNetworkResource(t, instance, serviceProfilesPath,
		`{"service_profile":{"metainfo":"m"}}`, admin)
	status, body := networkPolicySend(t, instance, http.MethodPost, flavorsPath+"/"+flavor+"/service_profiles",
		`{"service_profile":{"id":"`+bound+`"}}`, admin)
	require.Equal(t, http.StatusCreated, status, "%s", body)

	for _, test := range []struct {
		method, path, fields string
		status               int
	}{
		{http.MethodPost, serviceProfilesPath, `"enabled":null`, http.StatusBadRequest},
		{http.MethodPost, serviceProfilesPath, `"enabled":null,"driver":"a.B"`, http.StatusNotFound},
		{http.MethodPost, serviceProfilesPath, `"metainfo":false`, http.StatusBadRequest},
		{http.MethodPost, serviceProfilesPath, `"metainfo":[]`, http.StatusBadRequest},
		{http.MethodPost, serviceProfilesPath, `"metainfo":{},"driver":"` + driver + `"`, http.StatusInternalServerError},
		{http.MethodPost, serviceProfilesPath, `"metainfo":{"a":1}`, http.StatusInternalServerError},
		{http.MethodPut, serviceProfilesPath + "/" + bound, `"enabled":null`, http.StatusConflict},
		{http.MethodPut, serviceProfilesPath + "/" + bound, `"metainfo":{}`, http.StatusConflict},
		{http.MethodPut, serviceProfilesPath + "/" + flavor, `"metainfo":{}`, http.StatusNotFound},
	} {
		status, body := networkPolicySend(t, instance, test.method, test.path,
			`{"service_profile":{`+test.fields+`}}`, admin)

		assert.Equal(t, test.status, status, "%s: %s", test.fields, body)
	}

	status, body = networkPolicySend(t, instance, http.MethodPost, serviceProfilesPath,
		`{"service_profile":{"metainfo":0,"driver":"`+driver+`"}}`, admin)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	assert.Contains(t, string(body), `"metainfo":"0"`)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L633-L665
func TestFlavorBindingUpdateWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	flavor := createPolicyNetworkResource(t, instance, flavorsPath, `{"flavor":{"service_type":"QOS"}}`, admin)
	profile := createPolicyNetworkResource(t, instance, serviceProfilesPath,
		`{"service_profile":{"metainfo":"m"}}`, admin)
	collection := flavorsPath + "/" + flavor + "/service_profiles"
	put := func(body string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPut, collection+"/"+profile, body, admin)
	}
	unbound, _ := put(`{"service_profile":{}}`)
	status, body := networkPolicySend(t, instance, http.MethodPost, collection,
		`{"service_profile":{"id":"`+profile+`"}}`, admin)
	require.Equal(t, http.StatusCreated, status, "%s", body)

	readOnlyStatus, readOnly := put(`{"service_profile":{"id":"` + profile + `"}}`)
	emptyStatus, _ := put(`{"service_profile":{}}`)

	assert.Equal(t, http.StatusNotFound, unbound)
	assert.Equal(t, http.StatusBadRequest, readOnlyStatus)
	assert.JSONEq(t, neutronError("HTTPBadRequest", "Cannot update read-only attribute id"), string(readOnly))
	assert.Equal(t, http.StatusInternalServerError, emptyStatus)
}
