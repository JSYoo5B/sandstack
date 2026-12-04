package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/extraroutes"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/extraroute_db.py#L173-L252
func TestGophercloudUsesEncodedRouterRouteActionPaths(t *testing.T) {
	instance := startServer(t, "")
	resources := prepareRouterRouteActions(t, authenticate(t, instance))
	client, ctx := resources.service, t.Context()
	encoded := strings.Replace(resources.routerID, "-", "%2D", 1)
	first := routers.Route{DestinationCIDR: "192.0.2.0/24", NextHop: "10.66.0.2"}
	second := routers.Route{DestinationCIDR: first.DestinationCIDR, NextHop: "10.66.0.3"}
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/networks/"+resources.networkID+"/unavailable-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	routes := []routers.Route{first}
	added, err := extraroutes.Add(ctx, client, encoded, extraroutes.Opts{Routes: &routes}).Extract()
	require.NoError(t, err)
	assert.Equal(t, resources.routerID, added.ID)
	assert.Equal(t, routes, added.Routes)
	routes = []routers.Route{first, second, second}
	added, err = extraroutes.Add(ctx, client, encoded, extraroutes.Opts{Routes: &routes}).Extract()
	require.NoError(t, err)
	assert.ElementsMatch(t, []routers.Route{first, second}, added.Routes)
	routes = []routers.Route{first, {DestinationCIDR: first.DestinationCIDR, NextHop: "10.66.0.4"}}
	removed, err := extraroutes.Remove(ctx, client, encoded, extraroutes.Opts{Routes: &routes}).Extract()
	require.NoError(t, err)
	assert.Equal(t, resources.routerID, removed.ID)
	assert.Equal(t, []routers.Route{second}, removed.Routes)
	current, err := routers.Get(ctx, client, resources.routerID).Extract()
	require.NoError(t, err)
	assert.Equal(t, removed, current)
	_, err = networks.Get(ctx, client, resources.networkID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	parent, err := networks.Get(ctx, client, resources.networkID).Extract()
	require.NoError(t, err)
	assert.Equal(t, resources.networkID, parent.ID)
}

// https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/conf/policies/router.py#L411-L445
func TestEncodedRouterRouteActionsPreserveWireAndBodyBoundaries(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	secondary := authenticateSecond(t, instance)
	unscoped := unscopedNetworkClient(t, instance.URL)
	resources := prepareRouterRouteActions(t, provider)
	encoded := strings.Replace(resources.routerID, "-", "%2D", 1)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	const payload = `{"router":{"routes":[{"destination":"192.0.2.0/24","nexthop":"10.66.0.2"}]}}`
	baseline, err := routers.Get(t.Context(), resources.service, resources.routerID).Extract()
	require.NoError(t, err)

	for _, action := range []string{"add_extraroutes", "remove_extraroutes"} {
		path := routersPath + "/" + encoded + "/" + action
		status, headers, body := request(t, instance, http.MethodPut, path, payload, auth)
		if assert.Equal(t, http.StatusOK, status, "%s", body) {
			requireJSON(t, headers)
			var result struct {
				Router routers.Router `json:"router"`
			}
			require.NoError(t, json.Unmarshal(body, &result))
			want := *baseline
			if action == "add_extraroutes" {
				want.Routes = []routers.Route{{DestinationCIDR: "192.0.2.0/24", NextHop: "10.66.0.2"}}
			}
			assert.Equal(t, withoutRevisionState(want), withoutRevisionState(result.Router))
		}
		for _, denied := range []struct {
			token string
			code  int
		}{
			{"", http.StatusUnauthorized}, {"invalid", http.StatusUnauthorized},
			{secondary.Token(), http.StatusNotFound},
			{unscoped.ProviderClient.Token(), http.StatusForbidden},
		} {
			status, _, body := request(t, instance, http.MethodPut, path, payload,
				map[string]string{"X-Auth-Token": denied.token})
			assert.Equal(t, denied.code, status, "%s: %s", action, body)
		}
		for _, id := range []string{strings.Replace(resources.routerID, "-", "%252D", 1), "missing%2Drouter"} {
			status, _, body := request(t, instance, http.MethodPut,
				routersPath+"/"+id+"/"+action, payload, auth)
			assert.Equal(t, http.StatusNotFound, status, "%s", body)
		}
		before, err := routers.Get(t.Context(), resources.service, resources.routerID).Extract()
		require.NoError(t, err)
		for _, invalid := range []string{
			`{"router":{"routes":[{"destination":"192.0.2.0%2F24","nexthop":"10.66.0.2"}]}}`,
			`{"router":{"routes":[{"destination":"192.0.2.0/24","nexthop":"10.66.0.%32"}]}}`,
		} {
			status, _, body := request(t, instance, http.MethodPut, path, invalid, auth)
			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		}
		status, _, body = request(t, instance, http.MethodPut, path+"?fields=id", payload, auth)
		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		after, err := routers.Get(t.Context(), resources.service, resources.routerID).Extract()
		require.NoError(t, err)
		assert.Equal(t, before, after)
	}
}
