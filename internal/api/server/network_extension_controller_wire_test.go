package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	malformedNetworkBody = "Malformed request body: Cannot understand JSON."
	malformedIfMatch     = "Bad if-match request: Revision number etag must be in the format of revision_number=<int>."
	networkFailure       = "Request Failed: internal server error while processing your request."
)

func webobNotFound(detail string) string {
	message, _ := json.Marshal("The resource could not be found.<br /><br />\n" + detail + "\n\n")
	return `{"message":` + string(message) + `,"code":"404 Not Found","title":"Not Found"}`
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/resource.py#L68-L103
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/pecan_wsgi/hooks/query_parameters.py#L89-L123
func TestNeutronExtensionResourcesReadIfMatchBeforeTheRequestWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	owner := authenticate(t, instance)
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, owner.Token())
	flavor := createPolicyNetworkResource(t, instance, flavorsPath, `{"flavor":{"service_type":"QOS"}}`, admin)
	missing := "/" + missingSecurityGroupID

	for _, test := range []struct {
		method, path, body, match string
		status                    int
		kind, message             string
	}{
		{http.MethodPut, routersPath + missing, `{`, "x", 400, "MalformedRequestBody", malformedNetworkBody},
		{http.MethodPut, routersPath + missing, `{}`, "x", 400, "BadRequest", malformedIfMatch},
		{http.MethodPut, routersPath + missing, `{"router":{"bogus":1}}`, "x", 400, "BadRequest", malformedIfMatch},
		{http.MethodDelete, routersPath + missing, "", "x", 400, "BadRequest", malformedIfMatch},
		{http.MethodDelete, securityGroupsPath + missing, "{}", "x", 400, "BadRequest", malformedIfMatch},
		{http.MethodPut, routersPath + missing + "/add_router_interface", "", "x", 400, "BadRequest", malformedIfMatch},
		{http.MethodPost, routersPath, "", "x", 400, "BadRequest", malformedIfMatch},
		{http.MethodPost, routersPath, "", "1", 500, "HTTPInternalServerError", networkFailure},
		{http.MethodPost, flavorsPath + "/" + flavor + "/service_profiles", `{"service_profile":{"id":"x"}}`, "1", 500,
			"HTTPInternalServerError", networkFailure},
		{http.MethodDelete, networksPath + "/" + network, "{}", "x", 400, "HTTPBadRequest",
			"Request body is not supported in DELETE."},
		{http.MethodPut, networksPath + "/" + network, `{}`, "x", 400, "HTTPBadRequest",
			"Unable to find 'network' in request body"},
	} {
		t.Run(test.method+" "+test.path+" "+test.body+" "+test.match, func(t *testing.T) {
			status, _, body := request(t, instance, test.method, test.path, test.body,
				map[string]string{"X-Auth-Token": admin, "If-Match": "revision_number=" + test.match})

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, neutronErrorBody(test.kind, test.message), string(body))
		})
	}
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/resource.py#L68-L103
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/quotasv2.py#L82-L147
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/tagging.py#L191-L320
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/dhcpagentscheduler.py#L36-L66
func TestNeutronExtensionControllersReadBodiesWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	quota := quotasPath + "/" + tokenProjectID(t, owner)
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, owner.Token())
	tags := networksPath + "/" + network + "/tags"

	for _, test := range []struct {
		method, path, body string
		status             int
		kind, message      string
	}{
		{http.MethodGet, networkPath + "/v2.0/availability_zones", "{", 400, "MalformedRequestBody", malformedNetworkBody},
		{http.MethodGet, quotasPath, "{", 400, "MalformedRequestBody", malformedNetworkBody},
		{http.MethodGet, tags, "{", 400, "MalformedRequestBody", malformedNetworkBody},
		{http.MethodGet, networksPath + "/" + network + "/dhcp-agents", "{", 400, "MalformedRequestBody",
			malformedNetworkBody},
		{http.MethodGet, quotasPath, "{}", 500, "HTTPInternalServerError", networkFailure},
		{http.MethodGet, quota, "{}", 500, "HTTPInternalServerError", networkFailure},
		{http.MethodGet, quota + "/default", "{}", 500, "HTTPInternalServerError", networkFailure},
		{http.MethodGet, quota + "/details", "{}", 500, "HTTPInternalServerError", networkFailure},
		{http.MethodDelete, quota, "{}", 500, "HTTPInternalServerError", networkFailure},
		{http.MethodPut, tags, "", 500, "HTTPInternalServerError", networkFailure},
		{http.MethodPost, tags, "", 500, "HTTPInternalServerError", networkFailure},
	} {
		t.Run(test.method+" "+test.path+" "+test.body, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, test.method, test.path, test.body, admin)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, neutronErrorBody(test.kind, test.message), string(body))
		})
	}
	status, body := networkPolicySend(t, instance, http.MethodPut, tags, `{"tags":["red","blue"]}`, admin)
	require.Equal(t, http.StatusOK, status, "%s", body)

	removed, _ := networkPolicySend(t, instance, http.MethodDelete, tags+"/red", "{}", admin)
	_, remaining := networkPolicySend(t, instance, http.MethodGet, tags, "", admin)
	cleared, _ := networkPolicySend(t, instance, http.MethodDelete, tags, "{}", admin)
	_, empty := networkPolicySend(t, instance, http.MethodGet, tags, "", admin)

	assert.Equal(t, http.StatusNoContent, removed)
	assert.JSONEq(t, `{"tags":["blue"]}`, string(remaining))
	assert.Equal(t, http.StatusNoContent, cleared)
	assert.JSONEq(t, `{"tags":[]}`, string(empty))
}

// Neutron scopes the quota query to a manager's own project, so another
// project's overrides are absent from the list and read as the defaults.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/quota/driver.py#L56-L164
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/db/utils.py#L172-L191
func TestNeutronQuotasHideOverridesOfAnotherProjectFromAManagerWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	own := tokenProjectID(t, authenticate(t, instance))
	foreign := tokenProjectID(t, authenticateSecond(t, instance))
	admin := issueAdminToken(t, instance, "").ID
	manager := imagePolicyToken(t, instance, own, "manager")
	for project, limit := range map[string]string{own: "9", foreign: "7"} {
		status, body := networkPolicySend(t, instance, http.MethodPut, quotasPath+"/"+project,
			`{"quota":{"network":`+limit+`}}`, admin)
		require.Equal(t, http.StatusOK, status, "%s", body)
	}
	listed := func(token string) map[string]int {
		status, body := networkPolicySend(t, instance, http.MethodGet, quotasPath, "", token)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var response struct {
			Quotas []struct {
				ProjectID string `json:"project_id"`
				Network   int    `json:"network"`
			} `json:"quotas"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		limits := map[string]int{}
		for _, quota := range response.Quotas {
			limits[quota.ProjectID] = quota.Network
		}
		return limits
	}
	shown := func(token string) int {
		status, body := networkPolicySend(t, instance, http.MethodGet, quotasPath+"/"+foreign, "", token)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var response struct {
			Quota struct {
				Network int `json:"network"`
			} `json:"quota"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		return response.Quota.Network
	}

	assert.Equal(t, map[string]int{own: 9}, listed(manager))
	assert.Equal(t, map[string]int{own: 9, foreign: 7}, listed(admin))
	assert.Equal(t, 100, shown(manager))
	assert.Equal(t, 7, shown(admin))
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/extensions.py#L110-L147
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/pecan_wsgi/controllers/extensions.py#L36-L43
func TestNeutronExtensionDocumentsRefuseWritesWire(t *testing.T) {
	instance := startServer(t, "")
	headers := map[string]string{"X-Auth-Token": authenticate(t, instance).Token(), "Accept": "application/json"}
	document := networkExtensionsPath + "/router"
	pecan := neutronErrorBody("HTTPNotFound", "The resource could not be found.")

	for _, test := range []struct{ method, path, body, expected string }{
		{http.MethodPost, networkExtensionsPath, "", webobNotFound("Resource not found.")},
		{http.MethodPost, networkExtensionsPath, "{", webobNotFound("Resource not found.")},
		{http.MethodDelete, document, "", webobNotFound("Resource not found.")},
		{http.MethodDelete, networkExtensionsPath, "", pecan},
		{http.MethodPost, document, "", pecan},
	} {
		status, _, body := request(t, instance, test.method, test.path, test.body, headers)

		assert.Equal(t, http.StatusNotFound, status, "%s %s", test.method, test.path)
		assert.JSONEq(t, test.expected, string(body), "%s %s", test.method, test.path)
	}
	status, headersOut, body := request(t, instance, http.MethodGet, networkExtensionsPath+"/absent", "",
		map[string]string{"X-Auth-Token": headers["X-Auth-Token"], "Accept": "text/plain"})
	assert.Equal(t, http.StatusNotFound, status)
	assert.Equal(t, "text/plain; charset=UTF-8", headersOut.Get("Content-Type"))
	assert.Contains(t, string(body), "Extension with alias absent does not exist")
}
