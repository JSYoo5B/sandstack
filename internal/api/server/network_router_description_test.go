package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/standardattrdescription.py#L22-L27
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestGophercloudManagesRouterDescriptionWithoutChangingRouting(t *testing.T) {
	instance := startServer(t, "")
	resources := prepareRouterRouteActions(t, authenticate(t, instance))
	client, ctx := resources.service, t.Context()
	const description = "설명%2F+ router\n "
	initialDescription := description
	created, err := routers.Create(ctx, client, routers.CreateOpts{Name: "literal create", Description: description}).Extract()
	require.NoError(t, err)
	assert.Equal(t, description, created.Description)
	routes := []routers.Route{{DestinationCIDR: "192.0.2.0/24", NextHop: "10.66.0.2"}}
	_, err = routers.Update(ctx, client, resources.routerID, routers.UpdateOpts{
		Description: &initialDescription, GatewayInfo: &routers.GatewayInfo{NetworkID: externalNetworkID}, Routes: &routes,
	}).Extract()
	require.NoError(t, err)
	_, err = attributestags.ReplaceAll(ctx, client, "routers", resources.routerID,
		attributestags.ReplaceAllOpts{Tags: []string{"kept"}}).Extract()
	require.NoError(t, err)
	baseline, err := routers.Get(ctx, client, resources.routerID).Extract()
	require.NoError(t, err)
	portPages, err := ports.List(client, ports.ListOpts{DeviceID: resources.routerID}).AllPages(ctx)
	require.NoError(t, err)
	baselinePorts, err := ports.ExtractPorts(portPages)
	require.NoError(t, err)
	require.NotEmpty(t, baselinePorts)
	list := func(description string) []routers.Router {
		t.Helper()
		pages, err := routers.List(client, routers.ListOpts{Description: description}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := routers.ExtractRouters(pages)
		require.NoError(t, err)
		return listed
	}

	assert.ElementsMatch(t, []routers.Router{*created, *baseline}, list(description))

	next := "changed%31+ 설명"
	updated, err := routers.Update(ctx, client, baseline.ID, routers.UpdateOpts{Description: &next}).Extract()
	require.NoError(t, err)
	want := *baseline
	want.Description = next
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	assert.Equal(t, []routers.Router{*created}, list(description))
	assert.Equal(t, withoutRevisionState([]routers.Router{want}), withoutRevisionState(list(next)))
	updated, err = routers.Update(ctx, client, baseline.ID, routers.UpdateOpts{Name: "renamed router"}).Extract()
	require.NoError(t, err)
	want.Name = "renamed router"
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	empty := ""
	updated, err = routers.Update(ctx, client, baseline.ID, routers.UpdateOpts{Description: &empty}).Extract()
	require.NoError(t, err)
	want.Description = ""
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	read, err := routers.Get(ctx, client, baseline.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, updated, read)
	for _, port := range baselinePorts {
		current, err := ports.Get(ctx, client, port.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &port, current)
	}
}

// Repeated descriptions are OR filters; other keys are combined with AND.
// Empty-description filtering is SandStack's supported empty-string subset.
func TestNeutronRouterDescriptionFiltersAndAccess(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client, ctx := newBootClients(t, instance).network, t.Context()
	const literal = "literal%2F+ description"
	create := func(name, description string, enabled bool) *routers.Router {
		t.Helper()
		router, err := routers.Create(ctx, client, routers.CreateOpts{Name: name, Description: description, AdminStateUp: &enabled}).Extract()
		require.NoError(t, err)
		return router
	}
	first, other, empty := create("matching", literal, true), create("matching", "other", false), create("empty", "", true)
	unscoped := unscopedNetworkClient(t, instance.URL)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		payload := ""
		if method == http.MethodPut {
			payload = `{"router":{"description":"must not change"}}`
		}
		for _, denied := range []struct {
			token  string
			status int
		}{
			{"", http.StatusUnauthorized}, {"invalid-token", http.StatusUnauthorized},
			{second.Token(), http.StatusNotFound}, {unscoped.ProviderClient.Token(), http.StatusForbidden},
		} {
			status, _, body := request(t, instance, method, routersPath+"/"+first.ID, payload,
				map[string]string{"X-Auth-Token": denied.token})
			require.Equal(t, denied.status, status, "%s", body)
		}
	}
	retained, err := routers.Get(ctx, client, first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, first, retained)
	for _, filter := range []struct {
		query string
		want  []string
	}{
		{"description=" + url.QueryEscape(literal), []string{first.ID}},
		{"description=" + url.QueryEscape("literal/+ description"), []string{}},
		{"description=" + url.QueryEscape("literal%2F  description"), []string{}},
		{"description=" + url.QueryEscape(strings.Repeat("한", 256)), []string{}},
		{"description=null", []string{}},
		{"description=" + url.QueryEscape(literal) + "&description=other", []string{first.ID, other.ID}},
		{"description=" + url.QueryEscape(literal) + "&description=other&name=matching&admin_state_up=false", []string{other.ID}},
		{"description=&name=empty", []string{empty.ID}},
		{"description=other&name=empty", []string{}},
		{"name=matching", []string{first.ID, other.ID}},
	} {
		status, headers, body := request(t, instance, http.MethodGet, routersPath+"?"+filter.query, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var listed struct {
			Routers []routers.Router `json:"routers"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		require.NotNil(t, listed.Routers)
		ids := make([]string, len(listed.Routers))
		for i, router := range listed.Routers {
			ids[i] = router.ID
			if router.ID == first.ID {
				assert.Equal(t, literal, router.Description)
			}
		}
		assert.ElementsMatch(t, filter.want, ids, "%s", filter.query)
	}
}

func TestNeutronRouterDescriptionPaginationPreservesRepeatedFilters(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := newBootClients(t, instance).network
	const literal = "page%2F+ description"
	want := map[string]string{}
	for _, description := range []string{literal, "", "unmatched"} {
		router, err := routers.Create(t.Context(), client,
			routers.CreateOpts{Name: "paged descriptions", Description: description}).Extract()
		require.NoError(t, err)
		if description != "unmatched" {
			want[router.ID] = description
		}
	}
	query := url.Values{
		"description": {literal, ""}, "admin_state_up": {"true"},
		"name": {"paged descriptions"}, "limit": {"1"},
	}
	type descriptionPage struct {
		Routers []routers.Router `json:"routers"`
		Links   []portPageLink   `json:"routers_links"`
	}
	read := func(rawQuery string) descriptionPage {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, routersPath+"?"+rawQuery, "",
			map[string]string{"X-Auth-Token": provider.Token()})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page descriptionPage
		require.NoError(t, json.Unmarshal(body, &page))
		require.Len(t, page.Routers, 1)
		for _, router := range page.Routers {
			require.Contains(t, want, router.ID)
			assert.Equal(t, want[router.ID], router.Description)
			assert.Equal(t, "paged descriptions", router.Name)
			assert.True(t, router.AdminStateUp)
		}
		return page
	}
	link := func(page descriptionPage, rel, marker string) *url.URL {
		t.Helper()
		require.Len(t, page.Links, 2)
		assert.Equal(t, "next", page.Links[0].Rel)
		assert.Equal(t, "previous", page.Links[1].Rel)
		href := page.Links[0].Href
		if rel == "previous" {
			href = page.Links[1].Href
		}
		parsed, err := url.Parse(href)
		require.NoError(t, err)
		assert.Equal(t, instance.URL+routersPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
		expected, err := url.ParseQuery(query.Encode())
		require.NoError(t, err)
		expected.Set("marker", marker)
		if rel == "previous" {
			expected.Set("page_reverse", "True")
		}
		assert.Equal(t, expected, parsed.Query())
		return parsed
	}

	first := read(query.Encode())
	next := link(first, "next", first.Routers[0].ID)
	second := read(next.RawQuery)
	assert.NotEqual(t, first.Routers[0].ID, second.Routers[0].ID)
	assert.Equal(t, want, map[string]string{
		first.Routers[0].ID: first.Routers[0].Description, second.Routers[0].ID: second.Routers[0].Description,
	})
	previous := link(second, "previous", second.Routers[0].ID)
	revisited := read(previous.RawQuery)
	assert.Equal(t, first.Routers, revisited.Routers)
}

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/validators/__init__.py#L318-L337
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/attributes.py#L208-L237
func TestNeutronRouterDescriptionValidationPreservesRouting(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := prepareRouterRouteActions(t, provider)
	client, ctx := resources.service, t.Context()
	routes := []routers.Route{{DestinationCIDR: "192.0.2.0/24", NextHop: "10.66.0.2"}}
	baseline, err := routers.Update(ctx, client, resources.routerID, routers.UpdateOpts{
		GatewayInfo: &routers.GatewayInfo{NetworkID: externalNetworkID}, Routes: &routes,
	}).Extract()
	require.NoError(t, err)
	baselineNetwork, err := networks.Get(ctx, client, resources.networkID).Extract()
	require.NoError(t, err)
	baselineSubnet, err := subnets.Get(ctx, client, resources.subnetID).Extract()
	require.NoError(t, err)
	pages, err := ports.List(client, ports.ListOpts{}).AllPages(ctx)
	require.NoError(t, err)
	baselinePorts, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	listIDs := func() []string {
		t.Helper()
		pages, err := routers.List(client, routers.ListOpts{}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := routers.ExtractRouters(pages)
		require.NoError(t, err)
		ids := make([]string, len(listed))
		for i, router := range listed {
			ids[i] = router.ID
		}
		return ids
	}
	initialIDs := listIDs()
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	path := routersPath + "/" + baseline.ID
	status, headers, body := request(t, instance, http.MethodGet, path, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	var defaultWire struct {
		Router map[string]json.RawMessage `json:"router"`
	}
	require.NoError(t, json.Unmarshal(body, &defaultWire))
	require.Contains(t, defaultWire.Router, "description")
	assert.JSONEq(t, `""`, string(defaultWire.Router["description"]))
	tooLong := strings.Repeat("한", 256)
	for _, invalid := range []struct{ name, value, reason string }{
		{"null", "null", "'None' is not a valid string"},
		{"number", "42", "'42' is not a valid string"},
		{"array", "[]", "'[]' is not a valid string"},
		{"too many code points", fmt.Sprintf("%q", tooLong), "'" + tooLong + "' exceeds maximum length of 255"},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			expected := fmt.Sprintf(`{"NeutronError":{"type":"HTTPBadRequest","message":%q,"detail":""}}`,
				"Invalid input for description. Reason: "+invalid.reason+".")
			for _, operation := range []struct{ method, path string }{{http.MethodPost, routersPath}, {http.MethodPut, path}} {
				status, headers, body := request(t, instance, operation.method, operation.path,
					fmt.Sprintf(`{"router":{"name":"must not change","admin_state_up":false,"description":%s}}`, invalid.value), auth)
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
				requireJSON(t, headers)
				assert.JSONEq(t, expected, string(body))
				current, err := routers.Get(ctx, client, baseline.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, baseline, current)
				assert.ElementsMatch(t, initialIDs, listIDs())
				pages, err := ports.List(client, ports.ListOpts{}).AllPages(ctx)
				require.NoError(t, err)
				currentPorts, err := ports.ExtractPorts(pages)
				require.NoError(t, err)
				assert.ElementsMatch(t, baselinePorts, currentPorts)
				currentNetwork, err := networks.Get(ctx, client, resources.networkID).Extract()
				require.NoError(t, err)
				assert.Equal(t, baselineNetwork, currentNetwork)
				currentSubnet, err := subnets.Get(ctx, client, resources.subnetID).Extract()
				require.NoError(t, err)
				assert.Equal(t, baselineSubnet, currentSubnet)
			}
		})
	}
	atLimit := strings.Repeat("한", 255)
	status, headers, body = request(t, instance, http.MethodPost, routersPath,
		fmt.Sprintf(`{"router":{"description":%q}}`, atLimit), auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	requireJSON(t, headers)
	var accepted struct {
		Router routers.Router `json:"router"`
	}
	require.NoError(t, json.Unmarshal(body, &accepted))
	assert.Equal(t, atLimit, accepted.Router.Description)
	for _, description := range []string{strings.Repeat("한", 255), strings.Repeat("e\u0301", 127) + " ", " \t설명%2F+\n ", ""} {
		status, headers, body := request(t, instance, http.MethodPut, path,
			fmt.Sprintf(`{"router":{"description":%q}}`, description), auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var response struct {
			Router routers.Router `json:"router"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		want := *baseline
		want.Description = description
		assert.Equal(t, withoutRevisionState(want), withoutRevisionState(response.Router))
		current, err := routers.Get(ctx, client, baseline.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(current))
	}
}
