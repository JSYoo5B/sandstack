package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func portForwardingRequest(external, internal int, protocol, portID, address string) string {
	return fmt.Sprintf(`{"port_forwarding":{"external_port":%d,"internal_port":%d,"protocol":%q,`+
		`"internal_port_id":%q,"internal_ip_address":%q}}`, external, internal, protocol, portID, address)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/portforwarding/pf_plugin.py
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/floating_ip_port_forwarding.py
func TestPortForwardingErrorsWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	token := provider.Token()
	ctx := t.Context()
	floating, err := floatingips.Create(ctx, resources.service, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID,
	}).Extract()
	require.NoError(t, err)
	busy, err := ports.Create(ctx, resources.service, ports.CreateOpts{NetworkID: resources.networkID}).Extract()
	require.NoError(t, err)
	associated, err := floatingips.Create(ctx, resources.service, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID, PortID: busy.ID,
	}).Extract()
	require.NoError(t, err)
	collection := floatingIPsPath + "/" + floating.ID + "/port_forwardings"
	valid := portForwardingRequest(80, 80, "tcp", resources.portID, resources.fixedIP)
	id := createPolicyNetworkResource(t, instance, collection, valid, token)
	createPolicyNetworkResource(t, instance, collection,
		portForwardingRequest(81, 81, "tcp", resources.portID, resources.fixedIP), token)
	missing := "00000000-0000-0000-0000-000000000000"
	collision := func(key string, port int) string {
		return neutronError("BadRequest", fmt.Sprintf("Bad port_forwarding request: There is a port collision "+
			"with the %s. The following ranges collide: %d:%d and %d:%d.", key, port, port, port, port))
	}

	for _, test := range []struct {
		name, method, path, body string
		status                   int
		expected                 string
	}{
		{"missing attribute", http.MethodPost, collection, `{"port_forwarding":{}}`, http.StatusBadRequest,
			neutronError("HTTPBadRequest",
				"Failed to parse request. Required attribute 'internal_ip_address' not specified")},
		{"port range", http.MethodPost, collection,
			portForwardingRequest(0, 22, "tcp", resources.portID, resources.fixedIP), http.StatusBadRequest,
			neutronError("HTTPBadRequest",
				"Invalid input for external_port. Reason: '0' is too small - must be at least '1'.")},
		{"long description", http.MethodPut, collection + "/" + id,
			`{"port_forwarding":{"description":null}}`, http.StatusBadRequest,
			neutronError("HTTPBadRequest", "Invalid input for description. Reason: 'None' is not a valid string.")},
		{"range relation", http.MethodPost, collection, `{"port_forwarding":{"external_port_range":"100:102",` +
			`"internal_port_range":"200:201","protocol":"tcp","internal_port_id":"` + resources.portID +
			`","internal_ip_address":"` + resources.fixedIP + `"}}`, http.StatusBadRequest,
			neutronError("BadRequest", "Bad port_forwarding request: Invalid ranges of internal and/or external "+
				"ports. The relation between internal and external ports must be N-N or 1-N.")},
		{"range collision", http.MethodPost, collection, `{"port_forwarding":{"external_port_range":"79:80",` +
			`"internal_port":500,"protocol":"tcp","internal_port_id":"` + resources.portID +
			`","internal_ip_address":"` + resources.fixedIP + `"}}`, http.StatusBadRequest,
			neutronError("BadRequest", "Bad port_forwarding request: There is a port collision with the "+
				"external_port_range. The following ranges collide: 80:80 and 79:80.")},
		{"reversed range", http.MethodPost, collection, `{"port_forwarding":{"external_port_range":"9:8",` +
			`"protocol":"tcp","internal_port_id":"` + resources.portID + `","internal_ip_address":"` +
			resources.fixedIP + `"}}`, http.StatusBadRequest, neutronError("HTTPBadRequest",
			"Invalid input for external_port_range. Reason: First port in a port range must be lower than the second port.")},
		{"protocol", http.MethodPost, collection,
			portForwardingRequest(90, 22, "TCP", resources.portID, resources.fixedIP), http.StatusBadRequest,
			neutronError("HTTPBadRequest", "Invalid input for protocol. Reason: TCP is not in valid_values.")},
		{"internal socket", http.MethodPost, collection,
			portForwardingRequest(90, 80, "tcp", resources.portID, resources.fixedIP), http.StatusBadRequest,
			collision("internal_port_range", 80)},
		{"external port", http.MethodPost, collection,
			portForwardingRequest(80, 90, "tcp", resources.portID, resources.fixedIP), http.StatusBadRequest,
			collision("external_port_range", 80)},
		{"associated floating IP", http.MethodPost, floatingIPsPath + "/" + associated.ID + "/port_forwardings",
			portForwardingRequest(90, 90, "tcp", resources.portID, resources.fixedIP), http.StatusConflict,
			neutronError("FloatingIPPortAlreadyAssociated", "Cannot associate floating IP "+associated.FloatingIP+
				" ("+associated.ID+") with port "+resources.portID+" using fixed IP "+resources.fixedIP+
				", as that fixed IP already has a floating IP on external network "+resources.externalNetworkID+".")},
		{"associate forwarded floating IP", http.MethodPut, floatingIPsPath + "/" + floating.ID,
			`{"floatingip":{"port_id":"` + resources.portID + `"}}`, http.StatusConflict,
			neutronError("FipInUseByPortForwarding",
				"Floating IP "+floating.ID+" in use by Port Forwarding resources.")},
		{"update external conflict", http.MethodPut, collection + "/" + id,
			`{"port_forwarding":{"external_port":81}}`, http.StatusBadRequest,
			neutronError("BadRequest", "Bad port_forwarding request: Another port forwarding entry with the same "+
				"attributes already exists, conflicting values are {'floating_ip_address': '"+floating.FloatingIP+
				"', 'external_port': 81}.")},
		{"read-only", http.MethodPut, collection + "/" + id, `{"port_forwarding":{"id":"` + missing + `"}}`,
			http.StatusBadRequest, neutronError("HTTPBadRequest", "Cannot update read-only attribute id")},
		{"unknown entry", http.MethodDelete, collection + "/" + missing, "", http.StatusNotFound,
			neutronError("PortForwardingNotFound", "Port Forwarding "+missing+" could not be found.")},
		{"unknown floating IP", http.MethodGet, floatingIPsPath + "/" + missing + "/port_forwardings", "",
			http.StatusNotFound, neutronError("FloatingIPNotFound", "Floating IP "+missing+" could not be found.")},
		{"unsupported filter", http.MethodGet, collection + "?internal_port=80", "", http.StatusBadRequest,
			neutronError("HTTPBadRequest", "['internal_port'] is invalid attribute for filtering")},
		{"unknown filter", http.MethodGet, collection + "?color=red", "", http.StatusBadRequest,
			neutronError("HTTPBadRequest", "['color'] is invalid attribute for filtering")},
		{"unknown filter of an unknown floating IP", http.MethodGet,
			floatingIPsPath + "/" + missing + "/port_forwardings?internal_port_range=80:80", "", http.StatusBadRequest,
			neutronError("HTTPBadRequest", "['internal_port_range'] is invalid attribute for filtering")},
		{"sort without column", http.MethodGet, collection + "?sort_key=external_port&sort_dir=asc", "",
			http.StatusBadRequest, neutronError("BadRequest",
				"Bad portforwardings request: 'external_port' is an invalid attribute for sort key.")},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, test.method, test.path, test.body, token)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, test.expected, string(body))
		})
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/floatingip_port_forwarding.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/portforwarding/pf_plugin.py#L212-L291
func TestPortForwardingPolicyAndPortLifecycleWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	token := provider.Token()
	reader := imagePolicyToken(t, instance, tokenProjectID(t, provider), "reader")
	admin := issueAdminToken(t, instance, "").ID
	floating, err := floatingips.Create(t.Context(), resources.service, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID,
	}).Extract()
	require.NoError(t, err)
	collection := floatingIPsPath + "/" + floating.ID + "/port_forwardings"
	valid := portForwardingRequest(80, 80, "tcp", resources.portID, resources.fixedIP)
	id := createPolicyNetworkResource(t, instance, collection, valid, admin)

	createPolicyNetworkResource(t, instance, collection,
		portForwardingRequest(81, 81, "tcp", resources.portID, resources.fixedIP), token)
	_, page := networkPolicySend(t, instance, http.MethodGet, collection+"?limit=1", "", token)

	_, exposed := networkPolicySend(t, instance, http.MethodGet,
		floatingIPsPath+"/"+floating.ID+"?fields=port_forwardings", "", token)
	createStatus, create := networkPolicySend(t, instance, http.MethodPost, collection, valid, reader)
	deleteStatus, deleted := networkPolicySend(t, instance, http.MethodDelete, collection+"/"+id, "", reader)
	fieldsStatus, fields := networkPolicySend(t, instance, http.MethodGet,
		collection+"/"+id+"?fields=external_port", "", reader)
	interfaceStatus, interfaceBody := networkPolicySend(t, instance, http.MethodPut,
		routersPath+"/"+resources.routerID+"/remove_router_interface",
		`{"subnet_id":"`+resources.subnetID+`"}`, token)
	portStatus, portBody := networkPolicySend(t, instance, http.MethodDelete,
		portsPath+"/"+resources.portID, "", token)
	_, listed := networkPolicySend(t, instance, http.MethodGet, collection, "", token)
	_, released := networkPolicySend(t, instance, http.MethodGet, floatingIPsPath+"/"+floating.ID, "", token)

	assert.Contains(t, string(page), `"port_forwardings_links":[{"rel":"next","href":"`)
	var shown struct {
		FloatingIP struct {
			PortForwardings []map[string]any `json:"port_forwardings"`
		} `json:"floatingip"`
	}
	require.NoError(t, json.Unmarshal(exposed, &shown))
	require.Len(t, shown.FloatingIP.PortForwardings, 2)
	assert.Contains(t, shown.FloatingIP.PortForwardings, map[string]any{
		"id": id, "external_port": 80.0, "internal_port": 80.0, "protocol": "tcp",
		"internal_ip_address": resources.fixedIP, "internal_port_id": resources.portID,
	})
	assert.Equal(t, http.StatusForbidden, createStatus)
	assert.JSONEq(t, neutronPolicyRefusal("rule:create_floatingip_port_forwarding"), string(create))
	assert.Equal(t, http.StatusForbidden, deleteStatus)
	assert.JSONEq(t, neutronPolicyRefusal("rule:delete_floatingip_port_forwarding"), string(deleted))
	assert.Equal(t, http.StatusOK, fieldsStatus)
	assert.JSONEq(t, `{"port_forwarding":{"external_port":80}}`, string(fields))
	assert.Equal(t, http.StatusConflict, interfaceStatus, "%s", interfaceBody)
	assert.Contains(t, string(interfaceBody), "RouterInterfaceInUseByFloatingIP")
	assert.Equal(t, http.StatusNoContent, portStatus, "%s", portBody)
	assert.JSONEq(t, `{"port_forwardings":[]}`, string(listed))
	var body struct {
		FloatingIP struct {
			RouterID *string `json:"router_id"`
			Status   string  `json:"status"`
		} `json:"floatingip"`
	}
	require.NoError(t, json.Unmarshal(released, &body))
	assert.Nil(t, body.FloatingIP.RouterID)
	assert.Equal(t, "DOWN", body.FloatingIP.Status)
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/fip_pf_port_range.py
func TestPortForwardingRangeRepresentationWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	token := provider.Token()
	floating, err := floatingips.Create(t.Context(), resources.service, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID,
	}).Extract()
	require.NoError(t, err)
	collection := floatingIPsPath + "/" + floating.ID + "/port_forwardings"

	status, created := networkPolicySend(t, instance, http.MethodPost, collection,
		`{"port_forwarding":{"external_port_range":"100:102","internal_port_range":"22","protocol":"tcp",`+
			`"internal_port_id":"`+resources.portID+`","internal_ip_address":"`+resources.fixedIP+`"}}`, token)
	_, listed := networkPolicySend(t, instance, http.MethodGet,
		collection+"?external_port_range=100:102&fields=external_port&fields=external_port_range"+
			"&fields=internal_port&fields=internal_port_range", "", token)
	_, unmatched := networkPolicySend(t, instance, http.MethodGet, collection+"?external_port=100", "", token)

	require.Equal(t, http.StatusCreated, status, "%s", created)
	assert.Contains(t, string(created), `"external_port":null,"internal_port":22,`+
		`"external_port_range":"100:102","internal_port_range":"22:22"`)
	assert.JSONEq(t, `{"port_forwardings":[{"external_port_range":"100:102","internal_port":22,`+
		`"internal_port_range":"22:22"}]}`, string(listed))
	assert.JSONEq(t, `{"port_forwardings":[]}`, string(unmatched))
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/floating_ip_port_forwarding.py#L40-L69
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L402-L436
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/portforwarding/pf_plugin.py#L374-L429
func TestPortForwardingBulkCreateWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	token := provider.Token()
	reader := imagePolicyToken(t, instance, tokenProjectID(t, provider), "reader")
	floating, err := floatingips.Create(t.Context(), resources.service, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID,
	}).Extract()
	require.NoError(t, err)
	collection := floatingIPsPath + "/" + floating.ID + "/port_forwardings"
	item := func(port int) string {
		return portForwardingRequest(port, port, "tcp", resources.portID, resources.fixedIP)
	}
	bare := string(mustField(t, []byte(item(81)), "port_forwarding"))
	post := func(items, token string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPost, collection, `{"port_forwardings":[`+items+`]}`, token)
	}
	list := func() []byte {
		_, body := networkPolicySend(t, instance, http.MethodGet, collection+"?fields=external_port", "", token)
		return body
	}

	emptyStatus, empty := post("", token)
	invalidStatus, invalid := post(item(80)+`,{}`, reader)
	readerStatus, refused := post(item(80), reader)
	duplicateStatus, duplicate := post(item(80)+`,`+bare+`,`+item(80), token)
	undone := list()
	released, err := floatingips.Get(t.Context(), resources.service, floating.ID).Extract()
	require.NoError(t, err)
	createdStatus, created := post(item(80)+`,`+bare, token)
	singleStatus, single := networkPolicySend(t, instance, http.MethodPost, collection, item(80), token)

	assert.Equal(t, http.StatusBadRequest, emptyStatus)
	assert.JSONEq(t, neutronError("HTTPBadRequest", "Resources required"), string(empty))
	assert.Equal(t, http.StatusBadRequest, invalidStatus)
	assert.JSONEq(t, neutronError("HTTPBadRequest",
		"Failed to parse request. Required attribute 'internal_ip_address' not specified"), string(invalid))
	assert.Equal(t, http.StatusForbidden, readerStatus)
	assert.JSONEq(t, neutronPolicyRefusal("rule:create_floatingip_port_forwarding"), string(refused))
	assert.JSONEq(t, `{"port_forwardings":[]}`, string(undone))
	assert.Empty(t, released.RouterID)
	require.Equal(t, http.StatusCreated, createdStatus, "%s", created)
	var response struct {
		Forwardings []map[string]any `json:"port_forwardings"`
	}
	require.NoError(t, json.Unmarshal(created, &response))
	require.Len(t, response.Forwardings, 2)
	assert.EqualValues(t, 80, response.Forwardings[0]["external_port"])
	assert.EqualValues(t, 81, response.Forwardings[1]["external_port"])
	routed, err := floatingips.Get(t.Context(), resources.service, floating.ID).Extract()
	require.NoError(t, err)
	for _, forwarding := range response.Forwardings {
		assert.Equal(t, floating.ID, forwarding["floatingip_id"])
		assert.Equal(t, floating.FloatingIP, forwarding["floating_ip_address"])
		assert.NotEmpty(t, forwarding["router_id"])
		assert.Equal(t, routed.RouterID, forwarding["router_id"])
	}
	_, shown := networkPolicySend(t, instance, http.MethodGet,
		collection+"/"+response.Forwardings[0]["id"].(string), "", token)
	assert.NotContains(t, string(shown), "floatingip_id")
	listed := list()
	assert.Contains(t, string(listed), `{"external_port":80}`)
	assert.Contains(t, string(listed), `{"external_port":81}`)
	assert.Equal(t, singleStatus, duplicateStatus)
	assert.Equal(t, http.StatusBadRequest, singleStatus)
	assert.JSONEq(t, string(single), string(duplicate))
}
