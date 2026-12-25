package server_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const missingSecurityGroupID = "00000000-0000-4000-8000-000000000000"

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/body_validation.py#L30-L69
func TestNeutronCoreResourcesRefuseBodiesAsPecanDoes(t *testing.T) {
	wire := newNeutronWire(t)
	network := wire.createNetwork("body-network")["id"].(string)

	for member, path := range map[string]string{"network": networksPath, "subnet": subnetsPath, "port": portsPath} {
		missing := "Unable to find '" + member + "' in request body"
		for _, test := range []struct{ body, message string }{
			{"", missing},
			{`{}`, missing},
			{`{"other":{}}`, missing},
			{`{"` + member + `":null}`, missing},
			{`{`, "Body contains invalid data"},
			{`[]`, "Body contains invalid data"},
			{" ", "Body contains invalid data"},
			{`{"` + member + `":[]}`, "Object '" + member + "' contains invalid data"},
		} {
			refusal := wire.neutronError(http.MethodPost, path, test.body, http.StatusBadRequest)
			assert.Equal(t, "HTTPBadRequest", refusal["type"], "%s %q", member, test.body)
			assert.Equal(t, test.message, refusal["message"], "%s %q", member, test.body)
		}
	}
	refusal := wire.neutronError(http.MethodPut, networksPath+"/"+network, "", http.StatusBadRequest)
	assert.Equal(t, "Unable to find 'network' in request body", refusal["message"])

	created := wire.object(http.MethodPost, networksPath,
		`{"network":{"bogus":1},"network":{"name":"first","name":"last"}}`, http.StatusCreated, "network")
	assert.Equal(t, "last", created["name"])
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/userfilters.py#L17-L51
func TestNeutronCoreReadsFilterByEveryFieldsValue(t *testing.T) {
	wire := newNeutronWire(t)
	network := wire.createNetwork("empty-fields")["id"].(string)
	subnet := wire.createSubnet(network, "10.20.0.0/24")["id"].(string)
	port := wire.object(http.MethodPost, portsPath, `{"port":{"network_id":"`+network+`"}}`,
		http.StatusCreated, "port")["id"].(string)

	for member, path := range map[string]string{
		"network": networksPath + "/" + network, "subnet": subnetsPath + "/" + subnet, "port": portsPath + "/" + port,
	} {
		assert.Empty(t, wire.object(http.MethodGet, path+"?fields=", "", http.StatusOK, member))
	}
	status, body := wire.call(http.MethodGet, networksPath+"?name=empty-fields&fields=", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"networks":[{}]}`, string(body))

	group := wire.object(http.MethodPost, securityGroupsPath, `{"security_group":{"name":"all-fields"}}`,
		http.StatusCreated, "security_group")["id"].(string)
	assert.NotEmpty(t, wire.object(http.MethodGet, securityGroupsPath+"/"+group+"?fields=", "",
		http.StatusOK, "security_group"))
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/converters.py#L118-L148
func TestNeutronPortFixedIPsFilterRefusesEntriesWithoutKey(t *testing.T) {
	wire := newNeutronWire(t)
	network := wire.createNetwork("fixed-ips")["id"].(string)
	port := wire.object(http.MethodPost, portsPath, `{"port":{"network_id":"`+network+`"}}`,
		http.StatusCreated, "port")["id"].(string)

	for _, entry := range []string{"", "x"} {
		for _, path := range []string{portsPath, portsPath + "/" + port} {
			refusal := wire.neutronError(http.MethodGet, path+"?"+url.Values{"fixed_ips": {entry}}.Encode(), "",
				http.StatusBadRequest)
			assert.Equal(t, "InvalidInput", refusal["type"])
			assert.Equal(t, "Invalid input for operation: '"+entry+"' is not of the form <key>=[value].",
				refusal["message"])
		}
	}
	assert.Equal(t, []string{port}, wire.listedIDs(portsPath+"?fixed_ips=other%3Dx", "ports"))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L209-L219
func TestNeutronRuleTypeAndAvailabilityListsRefuseInvalidLimit(t *testing.T) {
	wire := newNeutronWire(t)

	for _, path := range []string{
		"/network/v2.0/qos/rule-types", "/network/v2.0/network-ip-availabilities",
	} {
		refusal := wire.neutronError(http.MethodGet, path+"?limit=abc", "", http.StatusBadRequest)
		assert.Equal(t, "Bad limit request: Limit must be an integer 0 or greater and not 'abc'.", refusal["message"])
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/controllers/resource.py#L47-L57
func TestNeutronRefusesUnsupportedMethodsWithNeutronError(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}
	const message = "The server could not comply with the request since it is either malformed or otherwise incorrect."

	for _, test := range []struct{ method, path string }{
		{http.MethodPatch, networksPath},
		{http.MethodPost, networksPath + "/" + missingSecurityGroupID},
		{http.MethodPatch, securityGroupsPath},
	} {
		status, headers, body := request(t, instance, test.method, test.path, "", auth)
		require.Equal(t, http.StatusMethodNotAllowed, status, "%s %s: %s", test.method, test.path, body)
		requireJSON(t, headers)
		assert.JSONEq(t, `{"NeutronError":{"type":"HTTPMethodNotAllowed","message":"`+message+`","detail":""}}`,
			string(body))

		status, _, body = request(t, instance, test.method, test.path, "", nil)
		assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
	status, _, body := request(t, instance, http.MethodPost, "/network/v2.0/extensions", "", auth)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/base.py#L42-L45
func TestGophercloudMissingRuleGroupPrecedesPortChecksForMember(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)

	_, err = rules.Create(t.Context(), client, rules.CreateOpts{
		SecGroupID: missingSecurityGroupID, Direction: rules.DirIngress, EtherType: rules.EtherType4,
		PortRangeMin: 22, PortRangeMax: 22,
	}).Extract()

	var response gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &response)
	assert.Equal(t, http.StatusNotFound, response.Actual)
	assert.JSONEq(t, `{"NeutronError":{"type":"SecurityGroupNotFound",`+
		`"message":"Security group `+missingSecurityGroupID+` does not exist","detail":""}}`, string(response.Body))
}

func TestNeutronChecksSecurityGroupRuleUpdatesBeforeFailing(t *testing.T) {
	wire := newNeutronWire(t)
	group := wire.object(http.MethodPost, securityGroupsPath, `{"security_group":{"name":"g"}}`,
		http.StatusCreated, "security_group")
	rule := wire.object(http.MethodPost, securityGroupRulesPath,
		`{"security_group_rule":{"security_group_id":"`+group["id"].(string)+`","direction":"ingress"}}`,
		http.StatusCreated, "security_group_rule")["id"].(string)

	for _, test := range []struct {
		id, body string
		status   int
		message  string
	}{
		{rule, `{}`, 400, "Resource body required"},
		{rule, `{"zz":{}}`, 400, "Unable to find 'security_group_rule' in request body"},
		{rule, `{"security_group_rule":{"zz":1}}`, 400, "Unrecognized attribute(s) 'zz'"},
		{rule, `{"security_group_rule":{"protocol":"tcp"}}`, 400, "Cannot update read-only attribute protocol"},
		{missingSecurityGroupID, `{"security_group_rule":{"description":"d"}}`, 404,
			"Security group rule " + missingSecurityGroupID + " does not exist"},
		{rule, `{"security_group_rule":{"description":"d"}}`, 500,
			"Request Failed: internal server error while processing your request."},
	} {
		refusal := wire.neutronError(http.MethodPut, securityGroupRulesPath+"/"+test.id, test.body, test.status)
		assert.Equal(t, test.message, refusal["message"], test.body)
	}
}
