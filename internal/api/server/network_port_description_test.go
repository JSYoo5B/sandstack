package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/standardattrdescription.py#L22-L27
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestGophercloudManagesPortDescriptionWithoutChangingBindings(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	client, ctx := resources.service, t.Context()
	group, err := groups.Create(ctx, client, groups.CreateOpts{Name: "description bindings"}).Extract()
	require.NoError(t, err)
	securityGroups := []string{group.ID}
	fixedIPs := []ports.IP{{SubnetID: resources.subnetID, IPAddress: "10.66.0.2"}}
	const description = "설명%2F+ port\n "
	created, err := ports.Create(ctx, client, portTagsCreateOpts{
		CreateOpts: ports.CreateOpts{
			NetworkID: resources.networkID, Name: "described port", Description: description,
			FixedIPs: fixedIPs, SecurityGroups: &securityGroups,
			AllowedAddressPairs: []ports.AddressPair{{IPAddress: "192.0.2.50", MACAddress: "fa:16:3e:00:01:02"}},
		},
		Tags: []string{"kept"},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, description, created.Description)
	assert.Equal(t, fixedIPs, created.FixedIPs)
	assert.Equal(t, securityGroups, created.SecurityGroups)
	assert.Equal(t, []string{"kept"}, created.Tags)
	read, err := ports.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, created, read)
	list := func(description string) []ports.Port {
		t.Helper()
		pages, err := ports.List(client, ports.ListOpts{NetworkID: resources.networkID, Description: description}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := ports.ExtractPorts(pages)
		require.NoError(t, err)
		return listed
	}
	assert.Equal(t, []ports.Port{*created}, list(description))
	parent, err := networks.Get(ctx, client, resources.networkID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/networks/"+resources.networkID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	updatedDescription := "changed%31+ 설명"

	updated, err := ports.Update(ctx, client, created.ID, ports.UpdateOpts{Description: &updatedDescription}).Extract()

	require.NoError(t, err)
	want := *created
	want.Description = updatedDescription
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	assert.Empty(t, list(description))
	assert.Equal(t, withoutRevisionState([]ports.Port{want}), withoutRevisionState(list(updatedDescription)))
	name := "renamed port"
	retained, err := ports.Update(ctx, client, created.ID, ports.UpdateOpts{Name: &name}).Extract()
	require.NoError(t, err)
	want.Name = name
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(retained))
	empty := ""
	cleared, err := ports.Update(ctx, client, created.ID, ports.UpdateOpts{Description: &empty}).Extract()
	require.NoError(t, err)
	want.Description = ""
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(cleared))
	status, headers, body := request(t, instance, http.MethodGet,
		portsPath+"?network_id="+resources.networkID+"&description=", "",
		map[string]string{"X-Auth-Token": provider.Token()})
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	var listed struct {
		Ports []ports.Port `json:"ports"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	assert.Equal(t, withoutRevisionState([]ports.Port{want}), withoutRevisionState(listed.Ports))
	require.NoError(t, ports.Delete(ctx, client, created.ID).ExtractErr())
	reused, err := ports.Create(ctx, client, ports.CreateOpts{NetworkID: resources.networkID, FixedIPs: fixedIPs}).Extract()
	require.NoError(t, err)
	assert.Equal(t, fixedIPs, reused.FixedIPs)
	assert.Empty(t, reused.Description)
	_, err = networks.Get(ctx, client, resources.networkID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(ctx, client, resources.networkID).Extract()
	require.NoError(t, err)
	assert.Equal(t, parent, recovered)
}

func TestGophercloudUpdatesExistingPortDescription(t *testing.T) {
	instance := startServer(t, "")
	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	created, err := ports.Create(t.Context(), resources.service, ports.CreateOpts{NetworkID: resources.networkID}).Extract()
	require.NoError(t, err)
	description := "updated%2F+ 설명"

	updated, err := ports.Update(t.Context(), resources.service, created.ID, ports.UpdateOpts{Description: &description}).Extract()

	require.NoError(t, err)
	want := *created
	want.Description = description
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	read, err := ports.Get(t.Context(), resources.service, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, updated, read)
}

// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/standardattrdescription.py#L22-L27
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/validators/__init__.py#L318-L337
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/attributes.py#L208-L237
func TestNeutronPortDescriptionWireValidationPreservesState(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	client, ctx := resources.service, t.Context()
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	status, headers, body := request(t, instance, http.MethodPost, portsPath,
		fmt.Sprintf(`{"port":{"network_id":%q,"name":"preserved"}}`, resources.networkID), auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	requireJSON(t, headers)
	var wire struct {
		Port map[string]json.RawMessage `json:"port"`
	}
	require.NoError(t, json.Unmarshal(body, &wire))
	require.Contains(t, wire.Port, "description")
	assert.JSONEq(t, `""`, string(wire.Port["description"]))
	var id string
	require.NoError(t, json.Unmarshal(wire.Port["id"], &id))
	baseline, err := ports.Get(ctx, client, id).Extract()
	require.NoError(t, err)
	path := portsPath + "/" + id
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
				{http.MethodPost, portsPath, fmt.Sprintf(`"network_id":%q,`, resources.networkID)},
				{http.MethodPut, path, ""},
			} {
				payload := fmt.Sprintf(`{"port":{%s"name":"must not change","description":%s,"fixed_ips":[{"subnet_id":%q,"ip_address":"10.66.0.50"}]}}`,
					operation.extra, invalid.value, resources.subnetID)
				status, headers, body := request(t, instance, operation.method, operation.path, payload, auth)
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
				requireJSON(t, headers)
				assert.JSONEq(t, expected, string(body))
				retained, err := ports.Get(ctx, client, id).Extract()
				require.NoError(t, err)
				assert.Equal(t, baseline, retained)
			}
			claimed, err := ports.Create(ctx, client, ports.CreateOpts{
				NetworkID: resources.networkID,
				FixedIPs:  []ports.IP{{SubnetID: resources.subnetID, IPAddress: "10.66.0.50"}},
			}).Extract()
			require.NoError(t, err)
			assert.Equal(t, []ports.IP{{SubnetID: resources.subnetID, IPAddress: "10.66.0.50"}}, claimed.FixedIPs)
			require.NoError(t, ports.Delete(ctx, client, claimed.ID).ExtractErr())
		})
	}
	atLimit := strings.Repeat("한", 255)
	status, headers, body = request(t, instance, http.MethodPost, portsPath,
		fmt.Sprintf(`{"port":{"network_id":%q,"description":%q}}`, resources.networkID, atLimit), auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	requireJSON(t, headers)
	var accepted struct {
		Port ports.Port `json:"port"`
	}
	require.NoError(t, json.Unmarshal(body, &accepted))
	assert.Equal(t, atLimit, accepted.Port.Description)
	for _, description := range []string{
		atLimit,
		strings.Repeat("e\u0301", 127) + " ",
		" \t설명%2F+\n ",
		"",
	} {
		status, headers, body := request(t, instance, http.MethodPut, path,
			fmt.Sprintf(`{"port":{"description":%q}}`, description), auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		require.NoError(t, json.Unmarshal(body, &wire))
		assert.JSONEq(t, fmt.Sprintf("%q", description), string(wire.Port["description"]))
		read, err := ports.Get(ctx, client, id).Extract()
		require.NoError(t, err)
		want := *baseline
		want.Description = description
		assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(read))
		status, headers, shown := request(t, instance, http.MethodGet, path, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", shown)
		requireJSON(t, headers)
		assert.JSONEq(t, string(body), string(shown))
	}
}

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/api_common.py#L77-L123
// Empty-description filtering is SandStack's supported empty-string subset.
func TestNeutronPortDescriptionFiltersAndAccess(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	client, ctx := resources.service, t.Context()
	const literal = "literal%2F+ description"
	create := func(networkID, name, description string) *ports.Port {
		t.Helper()
		port, err := ports.Create(ctx, client, ports.CreateOpts{
			NetworkID: networkID, Name: name, Description: description,
		}).Extract()
		require.NoError(t, err)
		return port
	}
	first := create(resources.networkID, "matching", literal)
	other := create(resources.networkID, "matching", "other")
	empty := create(resources.networkID, "empty", "")
	otherNetwork, err := networks.Create(ctx, client, networks.CreateOpts{Name: "other description network"}).Extract()
	require.NoError(t, err)
	elsewhere := create(otherNetwork.ID, "matching", literal)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	unscoped := unscopedNetworkClient(t, instance.URL)
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		payload := ""
		if method == http.MethodPut {
			payload = `{"port":{"description":"must not change"}}`
		}
		for _, denied := range []struct {
			token  string
			status int
		}{
			{"", http.StatusUnauthorized}, {"invalid-token", http.StatusUnauthorized},
			{second.Token(), http.StatusNotFound}, {unscoped.ProviderClient.Token(), http.StatusForbidden},
		} {
			status, _, body := request(t, instance, method, portsPath+"/"+first.ID, payload,
				map[string]string{"X-Auth-Token": denied.token})
			require.Equal(t, denied.status, status, "%s", body)
		}
	}
	retained, err := ports.Get(ctx, client, first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, first, retained)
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
		{"description=" + url.QueryEscape(literal) + "&description=other&name=matching&network_id=" + resources.networkID, []string{first.ID, other.ID}},
		{"description=&network_id=" + resources.networkID, []string{empty.ID}},
		{"description=other&name=empty", []string{}},
		{"network_id=" + resources.networkID, []string{first.ID, other.ID, empty.ID}},
	} {
		status, headers, body := request(t, instance, http.MethodGet, portsPath+"?"+filter.query, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var listed struct {
			Ports []struct {
				ID          string `json:"id"`
				Description string `json:"description"`
			} `json:"ports"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		require.NotNil(t, listed.Ports)
		ids := make([]string, len(listed.Ports))
		for i, port := range listed.Ports {
			ids[i] = port.ID
			if port.ID == first.ID || port.ID == elsewhere.ID {
				assert.Equal(t, literal, port.Description)
			}
		}
		assert.ElementsMatch(t, filter.want, ids, "%s", filter.query)
	}
}

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestNeutronPortDescriptionPaginationPreservesRepeatedFilters(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	const literal = "page%2F+ description"
	want := map[string]string{}
	for _, description := range []string{literal, "", "unmatched"} {
		port, err := ports.Create(t.Context(), resources.service, ports.CreateOpts{
			NetworkID: resources.networkID, Name: "paged descriptions", Description: description,
		}).Extract()
		require.NoError(t, err)
		if description != "unmatched" {
			want[port.ID] = description
		}
	}
	query := url.Values{
		"description": {literal, ""}, "network_id": {resources.networkID},
		"name": {"paged descriptions"}, "limit": {"1"},
	}
	type descriptionPage struct {
		Ports []ports.Port   `json:"ports"`
		Links []portPageLink `json:"ports_links"`
	}
	read := func(rawQuery string) descriptionPage {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, portsPath+"?"+rawQuery, "",
			map[string]string{"X-Auth-Token": provider.Token()})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page descriptionPage
		require.NoError(t, json.Unmarshal(body, &page))
		require.Len(t, page.Ports, 1)
		for _, port := range page.Ports {
			require.Contains(t, want, port.ID)
			assert.Equal(t, want[port.ID], port.Description)
			assert.Equal(t, resources.networkID, port.NetworkID)
			assert.Equal(t, "paged descriptions", port.Name)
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
		assert.Equal(t, instance.URL+portsPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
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
	next := link(first, "next", first.Ports[0].ID)
	second := read(next.RawQuery)
	assert.NotEqual(t, first.Ports[0].ID, second.Ports[0].ID)
	assert.Equal(t, want, map[string]string{
		first.Ports[0].ID: first.Ports[0].Description, second.Ports[0].ID: second.Ports[0].Description,
	})
	previous := link(second, "previous", second.Ports[0].ID)
	revisited := read(previous.RawQuery)
	assert.Equal(t, first.Ports, revisited.Ports)
}
