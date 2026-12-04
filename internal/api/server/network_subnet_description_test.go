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
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/standardattrdescription.py#L22-L27
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestGophercloudManagesSubnetDescriptionWithoutChangingAllocations(t *testing.T) {
	instance := startServer(t, "")
	client, ctx := newBootClients(t, instance).network, t.Context()
	parent, err := networks.Create(ctx, client, networks.CreateOpts{Name: "description parent"}).Extract()
	require.NoError(t, err)
	disabled, gateway := false, "10.94.0.1"
	const description = "설명%2F+ subnet\n "
	created, err := subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: parent.ID, Name: "described subnet", Description: description,
		CIDR: "10.94.0.0/24", IPVersion: gophercloud.IPv4, GatewayIP: &gateway, EnableDHCP: &disabled,
		AllocationPools: []subnets.AllocationPool{{Start: "10.94.0.10", End: "10.94.0.20"}},
		DNSNameservers:  []string{"203.0.113.53", "192.0.2.53"},
		HostRoutes:      []subnets.HostRoute{{DestinationCIDR: "203.0.113.0/24", NextHop: "10.94.0.2"}},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, description, created.Description)
	assert.False(t, created.EnableDHCP)
	assert.Equal(t, gateway, created.GatewayIP)
	_, err = attributestags.ReplaceAll(ctx, client, "subnets", created.ID,
		attributestags.ReplaceAllOpts{Tags: []string{"kept"}}).Extract()
	require.NoError(t, err)
	baseline, err := subnets.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, []string{"kept"}, baseline.Tags)
	port, err := ports.Create(ctx, client, ports.CreateOpts{
		NetworkID: parent.ID, FixedIPs: []ports.IP{{SubnetID: created.ID, IPAddress: "10.94.0.10"}},
	}).Extract()
	require.NoError(t, err)
	parentBaseline, err := networks.Get(ctx, client, parent.ID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/networks/"+parent.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	list := func(description string) []subnets.Subnet {
		t.Helper()
		pages, err := subnets.List(client, subnets.ListOpts{NetworkID: parent.ID, Description: description}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := subnets.ExtractSubnets(pages)
		require.NoError(t, err)
		return listed
	}
	assert.Equal(t, []subnets.Subnet{*baseline}, list(description))
	nextDescription := "changed%31+ 설명"

	updated, err := subnets.Update(ctx, client, created.ID, subnets.UpdateOpts{Description: &nextDescription}).Extract()

	require.NoError(t, err)
	want := *baseline
	want.Description = nextDescription
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	assert.Empty(t, list(description))
	assert.Equal(t, withoutRevisionState([]subnets.Subnet{want}), withoutRevisionState(list(nextDescription)))
	name := "renamed subnet"
	retained, err := subnets.Update(ctx, client, created.ID, subnets.UpdateOpts{Name: &name}).Extract()
	require.NoError(t, err)
	want.Name = name
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(retained))
	empty := ""
	cleared, err := subnets.Update(ctx, client, created.ID, subnets.UpdateOpts{Description: &empty}).Extract()
	require.NoError(t, err)
	want.Description = ""
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(cleared))
	current, err := subnets.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, cleared, current)
	unchangedPort, err := ports.Get(ctx, client, port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, port, unchangedPort)
	_, err = ports.Create(ctx, client, ports.CreateOpts{NetworkID: parent.ID, FixedIPs: port.FixedIPs}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	_, err = networks.Get(ctx, client, parent.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(ctx, client, parent.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, withoutRevisionState(parentBaseline), withoutRevisionState(recovered))
}

func TestGophercloudUpdatesExistingSubnetDescription(t *testing.T) {
	instance := startServer(t, "")
	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	baseline, err := subnets.Get(t.Context(), resources.service, resources.subnetID).Extract()
	require.NoError(t, err)
	description := "updated%2F+ 설명"

	updated, err := subnets.Update(t.Context(), resources.service, resources.subnetID,
		subnets.UpdateOpts{Description: &description}).Extract()

	require.NoError(t, err)
	want := *baseline
	want.Description = description
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	read, err := subnets.Get(t.Context(), resources.service, resources.subnetID).Extract()
	require.NoError(t, err)
	assert.Equal(t, updated, read)
}

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/validators/__init__.py#L318-L337
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/attributes.py#L208-L237
func TestNeutronSubnetDescriptionValidationPreservesAllocations(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, ctx := newBootClients(t, instance).network, t.Context()
	parent, err := networks.Create(ctx, client, networks.CreateOpts{Name: "validation parent"}).Extract()
	require.NoError(t, err)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	status, headers, body := request(t, instance, http.MethodPost, subnetsPath,
		fmt.Sprintf(`{"subnet":{"network_id":%q,"name":"preserved","cidr":"10.101.0.0/24","ip_version":4}}`, parent.ID), auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	requireJSON(t, headers)
	var wire struct {
		Subnet map[string]json.RawMessage `json:"subnet"`
	}
	require.NoError(t, json.Unmarshal(body, &wire))
	require.Contains(t, wire.Subnet, "description")
	assert.JSONEq(t, `""`, string(wire.Subnet["description"]))
	var id string
	require.NoError(t, json.Unmarshal(wire.Subnet["id"], &id))
	baseline, err := subnets.Get(ctx, client, id).Extract()
	require.NoError(t, err)
	port, err := ports.Create(ctx, client, ports.CreateOpts{NetworkID: parent.ID}).Extract()
	require.NoError(t, err)
	parentBaseline, err := networks.Get(ctx, client, parent.ID).Extract()
	require.NoError(t, err)
	listIDs := func() ([]string, []string) {
		t.Helper()
		pages, err := subnets.List(client, subnets.ListOpts{NetworkID: parent.ID}).AllPages(ctx)
		require.NoError(t, err)
		listedSubnets, err := subnets.ExtractSubnets(pages)
		require.NoError(t, err)
		subnetIDs := make([]string, len(listedSubnets))
		for i, subnet := range listedSubnets {
			subnetIDs[i] = subnet.ID
		}
		pages, err = networks.List(client, networks.ListOpts{}).AllPages(ctx)
		require.NoError(t, err)
		listedNetworks, err := networks.ExtractNetworks(pages)
		require.NoError(t, err)
		networkIDs := make([]string, len(listedNetworks))
		for i, network := range listedNetworks {
			networkIDs[i] = network.ID
		}
		return subnetIDs, networkIDs
	}
	initialSubnets, initialNetworks := listIDs()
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
			for _, operation := range []struct{ method, path, extra string }{
				{http.MethodPost, subnetsPath, fmt.Sprintf(`"network_id":%q,"cidr":"10.102.0.0/24","ip_version":4,`, parent.ID)},
				{http.MethodPut, subnetsPath + "/" + id, ""},
			} {
				status, headers, body := request(t, instance, operation.method, operation.path,
					fmt.Sprintf(`{"subnet":{%s"name":"must not change","enable_dhcp":false,"description":%s}}`, operation.extra, invalid.value), auth)
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
				requireJSON(t, headers)
				assert.JSONEq(t, expected, string(body))
				current, err := subnets.Get(ctx, client, id).Extract()
				require.NoError(t, err)
				assert.Equal(t, baseline, current)
				unchangedPort, err := ports.Get(ctx, client, port.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, port, unchangedPort)
				currentParent, err := networks.Get(ctx, client, parent.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, withoutRevisionState(parentBaseline), withoutRevisionState(currentParent))
				subnetIDs, networkIDs := listIDs()
				assert.ElementsMatch(t, initialSubnets, subnetIDs)
				assert.ElementsMatch(t, initialNetworks, networkIDs)
			}
			claimed, err := subnets.Create(ctx, client, subnets.CreateOpts{
				NetworkID: parent.ID, CIDR: "10.102.0.0/24", IPVersion: gophercloud.IPv4,
			}).Extract()
			require.NoError(t, err)
			assert.Equal(t, "10.102.0.0/24", claimed.CIDR)
			require.NoError(t, subnets.Delete(ctx, client, claimed.ID).ExtractErr())
		})
	}
	atLimit := strings.Repeat("한", 255)
	status, headers, body = request(t, instance, http.MethodPost, subnetsPath,
		fmt.Sprintf(`{"subnet":{"network_id":%q,"cidr":"10.103.0.0/24","ip_version":4,"description":%q}}`, parent.ID, atLimit), auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	requireJSON(t, headers)
	var accepted struct {
		Subnet subnets.Subnet `json:"subnet"`
	}
	require.NoError(t, json.Unmarshal(body, &accepted))
	assert.Equal(t, atLimit, accepted.Subnet.Description)
	for _, description := range []string{atLimit, strings.Repeat("e\u0301", 127) + " ", " \t설명%2F+\n ", ""} {
		status, headers, body := request(t, instance, http.MethodPut, subnetsPath+"/"+id,
			fmt.Sprintf(`{"subnet":{"description":%q}}`, description), auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		require.NoError(t, json.Unmarshal(body, &wire))
		assert.JSONEq(t, fmt.Sprintf("%q", description), string(wire.Subnet["description"]))
		current, err := subnets.Get(ctx, client, id).Extract()
		require.NoError(t, err)
		want := *baseline
		want.Description = description
		assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(current))
		status, _, shown := request(t, instance, http.MethodGet, subnetsPath+"/"+id, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", shown)
		assert.JSONEq(t, string(body), string(shown))
	}
}

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/api_common.py#L77-L145
// Empty-description filtering is SandStack's supported empty-string subset.
func TestNeutronSubnetDescriptionFiltersAndAccess(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client, ctx := newBootClients(t, instance).network, t.Context()
	parent, err := networks.Create(ctx, client, networks.CreateOpts{Name: "filter parent"}).Extract()
	require.NoError(t, err)
	otherParent, err := networks.Create(ctx, client, networks.CreateOpts{Name: "other parent"}).Extract()
	require.NoError(t, err)
	const literal = "literal%2F+ description"
	create := func(networkID, cidr, name, description string, dhcp bool) *subnets.Subnet {
		t.Helper()
		subnet, err := subnets.Create(ctx, client, subnets.CreateOpts{
			NetworkID: networkID, CIDR: cidr, Name: name, Description: description,
			IPVersion: gophercloud.IPv4, EnableDHCP: &dhcp,
		}).Extract()
		require.NoError(t, err)
		return subnet
	}
	first := create(parent.ID, "10.97.0.0/24", "matching", literal, true)
	other := create(parent.ID, "10.98.0.0/24", "matching", "other", false)
	empty := create(parent.ID, "10.99.0.0/24", "empty", "", true)
	elsewhere := create(otherParent.ID, "10.100.0.0/24", "matching", literal, true)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	unscoped := unscopedNetworkClient(t, instance.URL)
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		payload := ""
		if method == http.MethodPut {
			payload = `{"subnet":{"description":"must not change"}}`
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
			status, _, body := request(t, instance, method, subnetsPath+"/"+first.ID, payload,
				map[string]string{"X-Auth-Token": denied.token})
			require.Equal(t, denied.status, status, "%s", body)
		}
	}
	retained, err := subnets.Get(ctx, client, first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, first, retained)
	external, err := subnets.Get(ctx, client, externalSubnetID).Extract()
	require.NoError(t, err)
	for _, token := range []string{provider.Token(), second.Token(), unscoped.ProviderClient.Token()} {
		status, headers, body := request(t, instance, http.MethodGet, subnetsPath+"/"+externalSubnetID, "",
			map[string]string{"X-Auth-Token": token})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var shown struct {
			Subnet subnets.Subnet `json:"subnet"`
		}
		require.NoError(t, json.Unmarshal(body, &shown))
		assert.Equal(t, *external, shown.Subnet)
		for _, method := range []string{http.MethodPut, http.MethodDelete} {
			payload := ""
			if method == http.MethodPut {
				payload = `{"subnet":{"description":"must not change"}}`
			}
			status, _, body := request(t, instance, method, subnetsPath+"/"+externalSubnetID, payload,
				map[string]string{"X-Auth-Token": token})
			require.Equal(t, http.StatusForbidden, status, "%s", body)
			assertPortNeutronError(t, body, "PolicyNotAuthorized")
		}
	}
	unchangedExternal, err := subnets.Get(ctx, client, externalSubnetID).Extract()
	require.NoError(t, err)
	assert.Equal(t, external, unchangedExternal)
	for _, filter := range []struct {
		query string
		want  []string
	}{
		{"description=" + url.QueryEscape(literal), []string{first.ID, elsewhere.ID}},
		{"description=" + url.QueryEscape("literal/+ description"), []string{}},
		{"description=" + url.QueryEscape("literal%2F  description"), []string{}},
		{"description=" + url.QueryEscape(strings.Repeat("한", 256)), []string{}},
		{"description=null", []string{}},
		{"description=" + url.QueryEscape(literal) + "&description=other", []string{first.ID, other.ID, elsewhere.ID}},
		{"description=" + url.QueryEscape(literal) + "&description=other&name=matching&network_id=" + parent.ID, []string{first.ID, other.ID}},
		{"description=" + url.QueryEscape(literal) + "&description=other&enable_dhcp=false&network_id=" + parent.ID, []string{other.ID}},
		{"description=&network_id=" + parent.ID, []string{empty.ID}},
		{"description=other&name=empty", []string{}},
		{"network_id=" + parent.ID, []string{first.ID, other.ID, empty.ID}},
	} {
		status, headers, body := request(t, instance, http.MethodGet, subnetsPath+"?"+filter.query, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var listed struct {
			Subnets []subnets.Subnet `json:"subnets"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		require.NotNil(t, listed.Subnets)
		ids := make([]string, len(listed.Subnets))
		for i, subnet := range listed.Subnets {
			ids[i] = subnet.ID
			if subnet.ID == first.ID || subnet.ID == elsewhere.ID {
				assert.Equal(t, literal, subnet.Description)
			}
		}
		assert.ElementsMatch(t, filter.want, ids, "%s", filter.query)
	}
}

func TestNeutronSubnetDescriptionPaginationPreservesRepeatedFilters(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := newBootClients(t, instance).network
	parent, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "pagination parent"}).Extract()
	require.NoError(t, err)
	const literal = "page%2F+ description"
	want := map[string]string{}
	for i, description := range []string{literal, "", "unmatched"} {
		subnet, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
			NetworkID: parent.ID, Name: "paged descriptions", Description: description,
			CIDR: fmt.Sprintf("10.%d.0.0/24", 104+i), IPVersion: gophercloud.IPv4,
		}).Extract()
		require.NoError(t, err)
		if description != "unmatched" {
			want[subnet.ID] = description
		}
	}
	query := url.Values{
		"description": {literal, ""}, "network_id": {parent.ID}, "enable_dhcp": {"true"},
		"name": {"paged descriptions"}, "limit": {"1"},
	}
	type descriptionPage struct {
		Subnets []subnets.Subnet `json:"subnets"`
		Links   []portPageLink   `json:"subnets_links"`
	}
	read := func(rawQuery string) descriptionPage {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, subnetsPath+"?"+rawQuery, "",
			map[string]string{"X-Auth-Token": provider.Token()})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page descriptionPage
		require.NoError(t, json.Unmarshal(body, &page))
		require.Len(t, page.Subnets, 1)
		for _, subnet := range page.Subnets {
			require.Contains(t, want, subnet.ID)
			assert.Equal(t, want[subnet.ID], subnet.Description)
			assert.Equal(t, parent.ID, subnet.NetworkID)
			assert.Equal(t, "paged descriptions", subnet.Name)
			assert.True(t, subnet.EnableDHCP)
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
		assert.Equal(t, instance.URL+subnetsPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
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
	next := link(first, "next", first.Subnets[0].ID)
	second := read(next.RawQuery)
	assert.NotEqual(t, first.Subnets[0].ID, second.Subnets[0].ID)
	assert.Equal(t, want, map[string]string{
		first.Subnets[0].ID: first.Subnets[0].Description, second.Subnets[0].ID: second.Subnets[0].Description,
	})
	previous := link(second, "previous", second.Subnets[0].ID)
	revisited := read(previous.RawQuery)
	assert.Equal(t, first.Subnets, revisited.Subnets)
}
