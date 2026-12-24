package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	flavorsPath         = networkPath + "/v2.0/flavors"
	serviceProfilesPath = networkPath + "/v2.0/service_profiles"
	ovnProviderDriver   = "neutron.services.ovn_l3.service_providers.ovn.OvnDriver"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/flavors_db.py#L34-L225
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/ovn_l3/service_providers/driver_controller.py
func TestFlavoredRouterWire(t *testing.T) {
	instance := startServer(t, "")
	member := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID

	profileID := createPolicyNetworkResource(t, instance, serviceProfilesPath,
		`{"service_profile":{"driver":"`+ovnProviderDriver+`"}}`, admin)
	flavorID := createPolicyNetworkResource(t, instance, flavorsPath,
		`{"flavor":{"name":"gold","service_type":"L3_ROUTER_NAT"}}`, admin)
	routerBody := `{"router":{"flavor_id":"` + flavorID + `"}}`
	unboundStatus, unbound := networkPolicySend(t, instance, http.MethodPost, routersPath, routerBody, member)
	bindings := flavorsPath + "/" + flavorID + "/service_profiles"
	bindStatus, bound := networkPolicySend(t, instance, http.MethodPost, bindings,
		`{"service_profile":{"id":"`+profileID+`"}}`, admin)
	againStatus, again := networkPolicySend(t, instance, http.MethodPost, bindings,
		`{"service_profile":{"id":"`+profileID+`"}}`, admin)
	routerStatus, router := networkPolicySend(t, instance, http.MethodPost, routersPath, routerBody, member)
	require.Equal(t, http.StatusCreated, routerStatus, "%s", router)
	var created struct {
		Router struct {
			ID       string `json:"id"`
			FlavorID string `json:"flavor_id"`
		} `json:"router"`
	}
	require.NoError(t, json.Unmarshal(router, &created))
	changeStatus, change := networkPolicySend(t, instance, http.MethodPut, routersPath+"/"+created.Router.ID,
		`{"router":{"flavor_id":null}}`, member)
	flavorStatus, flavorInUse := networkPolicySend(t, instance, http.MethodDelete, flavorsPath+"/"+flavorID, "", admin)
	profileStatus, profileInUse := networkPolicySend(t, instance, http.MethodDelete,
		serviceProfilesPath+"/"+profileID, "", admin)
	showStatus, show := networkPolicySend(t, instance, http.MethodGet, flavorsPath+"/"+flavorID, "", member)
	bindingStatus, binding := networkPolicySend(t, instance, http.MethodGet, bindings+"/"+profileID, "", admin)
	unbindStatus, _ := networkPolicySend(t, instance, http.MethodDelete, bindings+"/"+profileID, "", admin)

	assert.Equal(t, http.StatusNotFound, unboundStatus)
	assert.JSONEq(t, neutronError("FlavorServiceProfileBindingNotFound",
		"Service Profile  is not associated with flavor "+flavorID+"."), string(unbound))
	assert.Equal(t, http.StatusCreated, bindStatus)
	assert.JSONEq(t, `{"service_profile":{"id":"`+flavorID+`"}}`, string(bound))
	assert.Equal(t, http.StatusConflict, againStatus)
	assert.JSONEq(t, neutronError("FlavorServiceProfileBindingExists",
		"Service Profile "+profileID+" is already associated with flavor "+flavorID+"."), string(again))
	assert.Equal(t, flavorID, created.Router.FlavorID)
	assert.Equal(t, http.StatusBadRequest, changeStatus)
	assert.JSONEq(t, neutronError("HTTPBadRequest", "Cannot update read-only attribute flavor_id"), string(change))
	assert.Equal(t, http.StatusConflict, flavorStatus)
	assert.JSONEq(t, neutronError("FlavorInUse", "Flavor "+flavorID+" is used by some service instance."),
		string(flavorInUse))
	assert.Equal(t, http.StatusConflict, profileStatus)
	assert.JSONEq(t, neutronError("ServiceProfileInUse",
		"Service Profile "+profileID+" is used by some service instance."), string(profileInUse))
	assert.Equal(t, http.StatusOK, showStatus)
	assert.JSONEq(t, `{"flavor":{"id":"`+flavorID+`","name":"gold","description":"",`+
		`"service_type":"L3_ROUTER_NAT","enabled":true,"service_profiles":["`+profileID+`"]}}`, string(show))
	assert.Equal(t, http.StatusOK, bindingStatus)
	assert.JSONEq(t, `{"service_profile":{}}`, string(binding))
	assert.Equal(t, http.StatusNoContent, unbindStatus)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/flavor.py
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/flavors.py
func TestFlavorRefusalsWire(t *testing.T) {
	instance := startServer(t, "")
	member := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	id := createPolicyNetworkResource(t, instance, flavorsPath, `{"flavor":{"service_type":"QOS"}}`, admin)
	missing := "00000000-0000-0000-0000-000000000000"

	for _, test := range []struct {
		name, method, path, body, token string
		status                          int
		want                            string
	}{
		{"create needs type", http.MethodPost, flavorsPath, `{"flavor":{}}`, admin, http.StatusBadRequest,
			neutronError("HTTPBadRequest", "Failed to parse request. Required attribute 'service_type' not specified")},
		{"unknown type", http.MethodPost, flavorsPath, `{"flavor":{"service_type":"VPN"}}`, admin,
			http.StatusBadRequest, neutronError("InvalidServiceType", "Invalid service type: VPN.")},
		{"member create", http.MethodPost, flavorsPath, `{"flavor":{"service_type":"QOS"}}`, member,
			http.StatusForbidden, neutronError("PolicyNotAuthorized", "rule:create_flavor is disallowed by policy")},
		{"member delete", http.MethodDelete, flavorsPath + "/" + id, "", member, http.StatusForbidden,
			neutronError("PolicyNotAuthorized", "rule:delete_flavor is disallowed by policy")},
		{"type is fixed", http.MethodPut, flavorsPath + "/" + id, `{"flavor":{"service_type":"QOS"}}`, admin,
			http.StatusBadRequest, neutronError("HTTPBadRequest", "Cannot update read-only attribute service_type")},
		{"missing flavor", http.MethodGet, flavorsPath + "/" + missing, "", member, http.StatusNotFound,
			neutronError("FlavorNotFound", "Flavor "+missing+" could not be found.")},
		{"empty profile", http.MethodPost, serviceProfilesPath, `{"service_profile":{"metainfo":{}}}`, admin,
			http.StatusBadRequest,
			neutronError("ServiceProfileEmpty", "Service Profile needs either a driver or metainfo.")},
		{"unknown driver", http.MethodPost, serviceProfilesPath, `{"service_profile":{"driver":"a.B"}}`, admin,
			http.StatusNotFound,
			neutronError("ServiceProfileDriverNotFound", "Service Profile driver a.B could not be found.")},
		{"unbound binding", http.MethodDelete, flavorsPath + "/" + id + "/service_profiles/" + missing, "", admin,
			http.StatusNotFound, neutronError("FlavorServiceProfileBindingNotFound",
				"Service Profile "+missing+" is not associated with flavor "+id+".")},
		{"member profiles", http.MethodGet, serviceProfilesPath, "", member, http.StatusOK,
			`{"service_profiles":[]}`},
		{"providers", http.MethodGet, networkPath + "/v2.0/service-providers", "", member, http.StatusOK,
			`{"service_providers":[{"service_type":"L3_ROUTER_NAT","name":"ovn","default":true}]}`},
		{"provider filter", http.MethodGet, networkPath + "/v2.0/service-providers?name=ha", "", member,
			http.StatusOK, `{"service_providers":[]}`},
		{"unknown provider filter", http.MethodGet, networkPath + "/v2.0/service-providers?bogus=1", "", member,
			http.StatusOK, `{"service_providers":[{"service_type":"L3_ROUTER_NAT","name":"ovn","default":true}]}`},
		{"provider driver filter", http.MethodGet, networkPath + "/v2.0/service-providers?driver=x", "", member,
			http.StatusOK, `{"service_providers":[]}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, test.method, test.path, test.body, test.token)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, test.want, string(body))
		})
	}
}
