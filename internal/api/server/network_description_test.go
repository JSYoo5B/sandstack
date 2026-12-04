package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/portsecurity"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/standardattrdescription.py#L22-L27
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestGophercloudManagesNetworkDescriptionWithStaleDetail(t *testing.T) {
	instance := startServer(t, "")
	client, ctx := newBootClients(t, instance).network, t.Context()
	disabled := false
	const description = "설명%2F+ network\n "
	var created securedNetwork
	err := networks.Create(ctx, client, portsecurity.NetworkCreateOptsExt{
		CreateOptsBuilder: networks.CreateOpts{
			Name: "described network", Description: description, AdminStateUp: &disabled,
			AvailabilityZoneHints: []string{"nova"},
		},
		PortSecurityEnabled: &disabled,
	}).ExtractInto(&created)
	require.NoError(t, err)
	assert.Equal(t, description, created.Description)
	assert.False(t, created.AdminStateUp)
	assert.False(t, created.PortSecurityEnabled)
	assert.Equal(t, []string{"nova"}, created.AvailabilityZoneHints)
	subnet, err := subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: created.ID, CIDR: "10.92.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	var port securedPort
	require.NoError(t, ports.Create(ctx, client, ports.CreateOpts{NetworkID: created.ID}).ExtractInto(&port))
	assert.False(t, port.PortSecurityEnabled)
	_, err = attributestags.ReplaceAll(ctx, client, "networks", created.ID,
		attributestags.ReplaceAllOpts{Tags: []string{"kept"}}).Extract()
	require.NoError(t, err)
	var baseline securedNetwork
	require.NoError(t, networks.Get(ctx, client, created.ID).ExtractInto(&baseline))
	assert.Equal(t, []string{subnet.ID}, baseline.Subnets)
	assert.Equal(t, []string{"kept"}, baseline.Tags)
	list := func(description string) []networks.Network {
		t.Helper()
		pages, err := networks.List(client, networks.ListOpts{Description: description}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := networks.ExtractNetworks(pages)
		require.NoError(t, err)
		return listed
	}
	assert.Equal(t, []networks.Network{baseline.Network}, list(description))
	control := "/_sandstack/network/networks/" + created.ID
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	for _, suffix := range []string{"/stale-detail", "/unavailable-detail"} {
		status, _, body := request(t, instance, http.MethodPut, control+suffix, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	nextDescription := "changed%31+ 설명"
	var updated securedNetwork

	require.NoError(t, networks.Update(ctx, client, created.ID,
		networks.UpdateOpts{Description: &nextDescription}).ExtractInto(&updated))

	want := baseline
	want.Description = nextDescription
	assert.Equal(t, withoutRevisionState(want), withoutRevisionState(updated))
	assert.Empty(t, list(description))
	assert.Equal(t, withoutRevisionState([]networks.Network{want.Network}), withoutRevisionState(list(nextDescription)))
	_, err = networks.Get(ctx, client, created.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	var stale securedNetwork
	require.NoError(t, networks.Get(ctx, client, created.ID).ExtractInto(&stale))
	assert.Equal(t, baseline, stale)
	status, _, body := request(t, instance, http.MethodDelete, control+"/stale-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	var current securedNetwork
	require.NoError(t, networks.Get(ctx, client, created.ID).ExtractInto(&current))
	assert.Equal(t, updated, current)
	name := "renamed network"
	var retained securedNetwork
	require.NoError(t, networks.Update(ctx, client, created.ID, networks.UpdateOpts{Name: &name}).ExtractInto(&retained))
	want.Name = name
	assert.Equal(t, withoutRevisionState(want), withoutRevisionState(retained))
	empty := ""
	var cleared securedNetwork
	require.NoError(t, networks.Update(ctx, client, created.ID, networks.UpdateOpts{Description: &empty}).ExtractInto(&cleared))
	want.Description = ""
	assert.Equal(t, withoutRevisionState(want), withoutRevisionState(cleared))
	var latest securedNetwork
	require.NoError(t, networks.Get(ctx, client, created.ID).ExtractInto(&latest))
	assert.Equal(t, cleared, latest)
	var unchangedPort securedPort
	require.NoError(t, ports.Get(ctx, client, port.ID).ExtractInto(&unchangedPort))
	assert.Equal(t, port, unchangedPort)
	unchangedSubnet, err := subnets.Get(ctx, client, subnet.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, subnet, unchangedSubnet)
}

func TestGophercloudUpdatesExistingNetworkDescription(t *testing.T) {
	instance := startServer(t, "")
	client := newBootClients(t, instance).network
	created, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "existing network"}).Extract()
	require.NoError(t, err)
	description := "updated%2F+ 설명"

	updated, err := networks.Update(t.Context(), client, created.ID, networks.UpdateOpts{Description: &description}).Extract()

	require.NoError(t, err)
	want := *created
	want.Description = description
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	read, err := networks.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, updated, read)
}

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/validators/__init__.py#L318-L337
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/attributes.py#L208-L237
func TestNeutronNetworkDescriptionValidationPreservesResources(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, ctx := newBootClients(t, instance).network, t.Context()
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	status, headers, body := request(t, instance, http.MethodPost, networksPath, `{"network":{"name":"preserved"}}`, auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	requireJSON(t, headers)
	var wire struct {
		Network map[string]json.RawMessage `json:"network"`
	}
	require.NoError(t, json.Unmarshal(body, &wire))
	require.Contains(t, wire.Network, "description")
	assert.JSONEq(t, `""`, string(wire.Network["description"]))
	var id string
	require.NoError(t, json.Unmarshal(wire.Network["id"], &id))
	subnet, err := subnets.Create(ctx, client, subnets.CreateOpts{NetworkID: id, CIDR: "10.93.0.0/24", IPVersion: gophercloud.IPv4}).Extract()
	require.NoError(t, err)
	port, err := ports.Create(ctx, client, ports.CreateOpts{NetworkID: id}).Extract()
	require.NoError(t, err)
	baseline, err := networks.Get(ctx, client, id).Extract()
	require.NoError(t, err)
	listIDs := func() []string {
		t.Helper()
		pages, err := networks.List(client, networks.ListOpts{}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := networks.ExtractNetworks(pages)
		require.NoError(t, err)
		ids := make([]string, len(listed))
		for i, network := range listed {
			ids[i] = network.ID
		}
		return ids
	}
	initialIDs := listIDs()
	path := networksPath + "/" + id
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
			for _, operation := range []struct{ method, path string }{
				{http.MethodPost, networksPath}, {http.MethodPut, path},
			} {
				status, headers, body := request(t, instance, operation.method, operation.path,
					fmt.Sprintf(`{"network":{"name":"must not change","admin_state_up":false,"description":%s}}`, invalid.value), auth)
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
				requireJSON(t, headers)
				assert.JSONEq(t, expected, string(body))
				retained, err := networks.Get(ctx, client, id).Extract()
				require.NoError(t, err)
				assert.Equal(t, baseline, retained)
				unchangedSubnet, err := subnets.Get(ctx, client, subnet.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, subnet, unchangedSubnet)
				unchangedPort, err := ports.Get(ctx, client, port.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, port, unchangedPort)
				assert.ElementsMatch(t, initialIDs, listIDs())
			}
		})
	}
	atLimit := strings.Repeat("한", 255)
	status, headers, body = request(t, instance, http.MethodPost, networksPath,
		fmt.Sprintf(`{"network":{"description":%q}}`, atLimit), auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	requireJSON(t, headers)
	var accepted struct {
		Network networks.Network `json:"network"`
	}
	require.NoError(t, json.Unmarshal(body, &accepted))
	assert.Equal(t, atLimit, accepted.Network.Description)
	for _, description := range []string{atLimit, strings.Repeat("e\u0301", 127) + " ", " \t설명%2F+\n ", ""} {
		status, headers, body := request(t, instance, http.MethodPut, path,
			fmt.Sprintf(`{"network":{"description":%q}}`, description), auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		require.NoError(t, json.Unmarshal(body, &wire))
		assert.JSONEq(t, fmt.Sprintf("%q", description), string(wire.Network["description"]))
		current, err := networks.Get(ctx, client, id).Extract()
		require.NoError(t, err)
		want := *baseline
		want.Description = description
		assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(current))
		status, _, shown := request(t, instance, http.MethodGet, path, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", shown)
		assert.JSONEq(t, string(body), string(shown))
	}
}

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/api_common.py#L77-L145
// Empty-description filtering is SandStack's supported empty-string subset.
func TestNeutronNetworkDescriptionFiltersAndAccess(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client, ctx := newBootClients(t, instance).network, t.Context()
	const literal = "literal%2F+ description"
	create := func(name, description string) *networks.Network {
		t.Helper()
		network, err := networks.Create(ctx, client, networks.CreateOpts{Name: name, Description: description}).Extract()
		require.NoError(t, err)
		return network
	}
	first, other, empty := create("matching", literal), create("matching", "other"), create("empty", "")
	unscoped := unscopedNetworkClient(t, instance.URL)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		payload := ""
		if method == http.MethodPut {
			payload = `{"network":{"description":"must not change"}}`
		}
		unscopedStatus := http.StatusForbidden
		if method == http.MethodGet {
			unscopedStatus = http.StatusNotFound
		}
		for _, denied := range []struct {
			token  string
			status int
		}{
			{"", http.StatusUnauthorized}, {"invalid-token", http.StatusUnauthorized},
			{second.Token(), http.StatusNotFound}, {unscoped.ProviderClient.Token(), unscopedStatus},
		} {
			status, _, body := request(t, instance, method, networksPath+"/"+first.ID, payload,
				map[string]string{"X-Auth-Token": denied.token})
			require.Equal(t, denied.status, status, "%s", body)
		}
	}
	retained, err := networks.Get(ctx, client, first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, first, retained)
	external, err := networks.Get(ctx, client, externalNetworkID).Extract()
	require.NoError(t, err)
	for _, token := range []string{provider.Token(), second.Token(), unscoped.ProviderClient.Token()} {
		status, headers, body := request(t, instance, http.MethodGet, networksPath+"/"+externalNetworkID, "",
			map[string]string{"X-Auth-Token": token})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var shown struct {
			Network networks.Network `json:"network"`
		}
		require.NoError(t, json.Unmarshal(body, &shown))
		assert.Equal(t, *external, shown.Network)
		for _, method := range []string{http.MethodPut, http.MethodDelete} {
			payload := ""
			if method == http.MethodPut {
				payload = `{"network":{"description":"must not change"}}`
			}
			status, _, body := request(t, instance, method, networksPath+"/"+externalNetworkID, payload,
				map[string]string{"X-Auth-Token": token})
			require.Equal(t, http.StatusForbidden, status, "%s", body)
			assertPortNeutronError(t, body, "PolicyNotAuthorized")
		}
	}
	unchangedExternal, err := networks.Get(ctx, client, externalNetworkID).Extract()
	require.NoError(t, err)
	assert.Equal(t, external, unchangedExternal)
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
		{"description=" + url.QueryEscape(literal) + "&description=other&name=matching&admin_state_up=true", []string{first.ID, other.ID}},
		{"description=&name=empty", []string{empty.ID}},
		{"description=other&name=empty", []string{}},
		{"name=matching", []string{first.ID, other.ID}},
	} {
		status, headers, body := request(t, instance, http.MethodGet, networksPath+"?"+filter.query, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var listed struct {
			Networks []networks.Network `json:"networks"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		require.NotNil(t, listed.Networks)
		ids := make([]string, len(listed.Networks))
		for i, network := range listed.Networks {
			ids[i] = network.ID
			if network.ID == first.ID {
				assert.Equal(t, literal, network.Description)
			}
		}
		assert.ElementsMatch(t, filter.want, ids, "%s", filter.query)
	}
}

func TestNeutronNetworkDescriptionPaginationPreservesRepeatedFilters(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := newBootClients(t, instance).network
	const literal = "page%2F+ description"
	want := map[string]string{}
	for _, description := range []string{literal, "", "unmatched"} {
		network, err := networks.Create(t.Context(), client,
			networks.CreateOpts{Name: "paged descriptions", Description: description}).Extract()
		require.NoError(t, err)
		if description != "unmatched" {
			want[network.ID] = description
		}
	}
	query := url.Values{
		"description": {literal, ""}, "admin_state_up": {"true"},
		"name": {"paged descriptions"}, "limit": {"1"},
	}
	type descriptionPage struct {
		Networks []networks.Network `json:"networks"`
		Links    []portPageLink     `json:"networks_links"`
	}
	read := func(rawQuery string) descriptionPage {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, networksPath+"?"+rawQuery, "",
			map[string]string{"X-Auth-Token": provider.Token()})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page descriptionPage
		require.NoError(t, json.Unmarshal(body, &page))
		require.Len(t, page.Networks, 1)
		for _, network := range page.Networks {
			require.Contains(t, want, network.ID)
			assert.Equal(t, want[network.ID], network.Description)
			assert.Equal(t, "paged descriptions", network.Name)
			assert.True(t, network.AdminStateUp)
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
		assert.Equal(t, instance.URL+networksPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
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
	next := link(first, "next", first.Networks[0].ID)
	second := read(next.RawQuery)
	assert.NotEqual(t, first.Networks[0].ID, second.Networks[0].ID)
	assert.Equal(t, want, map[string]string{
		first.Networks[0].ID: first.Networks[0].Description, second.Networks[0].ID: second.Networks[0].Description,
	})
	previous := link(second, "previous", second.Networks[0].ID)
	revisited := read(previous.RawQuery)
	assert.Equal(t, first.Networks, revisited.Networks)
}
