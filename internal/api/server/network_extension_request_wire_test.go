package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/resource.py#L65-L98
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L619-L752
func TestNeutronExtensionResourceBodyRefusals(t *testing.T) {
	wire := newNeutronWire(t)
	router := wire.object(http.MethodPost, routersPath, `{"router":{"name":"bodies"}}`, http.StatusCreated, "router")
	member := routersPath + "/" + router["id"].(string)
	const (
		required  = "Resource body required"
		invalid   = "Body contains invalid data"
		malformed = "Malformed request body: Cannot understand JSON."
		failure   = "Request Failed: internal server error while processing your request."
	)

	for _, test := range []struct {
		method, path, body string
		status             int
		kind, message      string
	}{
		{http.MethodPost, routersPath, "", 400, "HTTPBadRequest", required},
		{http.MethodPost, routersPath, "{}", 400, "HTTPBadRequest", required},
		{http.MethodPost, securityGroupsPath, "null", 400, "HTTPBadRequest", required},
		{http.MethodPost, routersPath, `[1]`, 400, "HTTPBadRequest", invalid},
		{http.MethodPost, routersPath, `{`, 400, "MalformedRequestBody", malformed},
		{http.MethodPost, routersPath, `{"trunk":{}}`, 400, "HTTPBadRequest", "Unable to find 'router' in request body"},
		{http.MethodPut, member, `{"trunk":{}}`, 400, "HTTPBadRequest", "Unable to find 'router' in request body"},
		{http.MethodPost, securityGroupsPath, `{"x":{}}`, 400, "HTTPBadRequest",
			"Unable to find 'security_group' in request body"},
		{http.MethodPost, floatingIPsPath, `{"floatingip":null}`, 400, "HTTPBadRequest",
			"Unable to find 'floatingip' in request body"},
		{http.MethodPut, member, "", 400, "BadRequest", "Bad body request: Invalid format: b''."},
		{http.MethodPut, member, `"it's"`, 400, "BadRequest", `Bad body request: Invalid format: b'"it\'s"'.`},
		{http.MethodPut, member, "{}", 400, "HTTPBadRequest", required},
		{http.MethodPut, member, "[]", 500, "HTTPInternalServerError", failure},
		{http.MethodPut, member + "/add_router_interface", "x", 400, "MalformedRequestBody", malformed},
		{http.MethodDelete, member, "x", 400, "MalformedRequestBody", malformed},
		{http.MethodGet, member, "x", 400, "MalformedRequestBody", malformed},
	} {
		t.Run(test.method+" "+strings.TrimPrefix(test.path, networkPath)+" "+test.body, func(t *testing.T) {
			status, body := wire.call(test.method, test.path, test.body)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, neutronErrorBody(test.kind, test.message), string(body))
		})
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L297-L309
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/query_parameters.py#L89-L100
func TestNeutronListReportsSortingAndLimitErrorsByServingPath(t *testing.T) {
	wire := newNeutronWire(t)
	const query = "?limit=x&sort_key=name"
	sorting := neutronErrorBody("HTTPBadRequest", "The number of sort_keys and sort_dirs must be same")
	limit := neutronErrorBody("BadRequest",
		"Bad limit request: Limit must be an integer 0 or greater and not 'x'.")

	for path, expected := range map[string]string{
		routersPath: sorting, securityGroupsPath: sorting, floatingIPsPath: sorting, networksPath: limit,
	} {
		status, body := wire.call(http.MethodGet, path+query, "")

		assert.Equal(t, http.StatusBadRequest, status, path)
		assert.JSONEq(t, expected, string(body), path)
	}
}

func TestNeutronRouterShowIgnoresQueryGophercloud(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	created, err := routers.Create(t.Context(), client, routers.CreateOpts{Name: "queried"}).Extract()
	require.NoError(t, err)

	var shown struct {
		Router routers.Router `json:"router"`
	}
	_, err = client.Get(t.Context(), client.ServiceURL("routers", created.ID)+"?limit=x&unknown=1", &shown, nil)

	require.NoError(t, err)
	assert.Equal(t, "queried", shown.Router.Name)
}
