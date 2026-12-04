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
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/standardattrdescription.py#L22-L27
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestGophercloudManagesFloatingIPDescriptionWithoutChangingAssociation(t *testing.T) {
	instance := startServer(t, "")
	resources := createFloatingIPResources(t, authenticate(t, instance))
	client, ctx := resources.service, t.Context()
	const description = "설명%2F+ floating IP\n "
	created, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID, PortID: resources.portID,
		FixedIP: resources.fixedIP, Description: description,
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, description, created.Description)
	assert.Equal(t, "203.0.113.3", created.FloatingIP)
	_, err = attributestags.ReplaceAll(ctx, client, "floatingips", created.ID,
		attributestags.ReplaceAllOpts{Tags: []string{"kept"}}).Extract()
	require.NoError(t, err)
	baseline, err := floatingips.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "ACTIVE", baseline.Status)
	port, err := ports.Get(ctx, client, resources.portID).Extract()
	require.NoError(t, err)
	list := func(description string) []floatingips.FloatingIP {
		t.Helper()
		pages, err := floatingips.List(client, floatingips.ListOpts{Description: description}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := floatingips.ExtractFloatingIPs(pages)
		require.NoError(t, err)
		return listed
	}

	assert.Equal(t, []floatingips.FloatingIP{*baseline}, list(description))

	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/floatingips/"+created.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	next := "changed%31+ 설명"
	updated, err := floatingips.Update(ctx, client, baseline.ID, floatingips.UpdateOpts{Description: &next}).Extract()
	require.NoError(t, err)
	want := *baseline
	want.Description = next
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	assert.Empty(t, list(description))
	assert.Equal(t, withoutRevisionState([]floatingips.FloatingIP{want}), withoutRevisionState(list(next)))
	_, err = floatingips.Get(ctx, client, baseline.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	read, err := floatingips.Get(ctx, client, baseline.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(read))
	updated, err = floatingips.Update(ctx, client, baseline.ID, floatingips.UpdateOpts{PortID: &resources.portID}).Extract()
	require.NoError(t, err)
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	empty := ""
	updated, err = floatingips.Update(ctx, client, baseline.ID, floatingips.UpdateOpts{Description: &empty}).Extract()
	require.NoError(t, err)
	want.Description = ""
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	read, err = floatingips.Get(ctx, client, baseline.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, updated, read)
	currentPort, err := ports.Get(ctx, client, resources.portID).Extract()
	require.NoError(t, err)
	assert.Equal(t, port, currentPort)
	require.NoError(t, floatingips.Delete(ctx, client, baseline.ID).ExtractErr())
	reused, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID, PortID: resources.portID,
	}).Extract()
	require.NoError(t, err)
	assert.NotEqual(t, baseline.ID, reused.ID)
	assert.Equal(t, baseline.FloatingIP, reused.FloatingIP)
	assert.Equal(t, resources.portID, reused.PortID)
}

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
// Empty-description filtering is SandStack's supported empty-string subset.
func TestNeutronFloatingIPDescriptionFiltersAndAccess(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	resources := createFloatingIPResources(t, provider)
	client, ctx := resources.service, t.Context()
	const literal = "literal%2F+ description"
	create := func(description, portID string) *floatingips.FloatingIP {
		t.Helper()
		created, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
			FloatingNetworkID: resources.externalNetworkID, Description: description, PortID: portID,
		}).Extract()
		require.NoError(t, err)
		read, err := floatingips.Get(ctx, client, created.ID).Extract()
		require.NoError(t, err)
		return read
	}
	first, other, empty := create(literal, resources.portID), create("other", ""), create("", "")
	unscoped := unscopedNetworkClient(t, instance.URL)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		payload := ""
		if method == http.MethodPut {
			payload = `{"floatingip":{"description":"must not change"}}`
		}
		for _, denied := range []struct {
			token  string
			status int
		}{
			{"", http.StatusUnauthorized}, {"invalid-token", http.StatusUnauthorized},
			{second.Token(), http.StatusNotFound}, {unscoped.ProviderClient.Token(), http.StatusForbidden},
		} {
			status, _, body := request(t, instance, method, floatingIPsPath+"/"+first.ID, payload,
				map[string]string{"X-Auth-Token": denied.token})
			require.Equal(t, denied.status, status, "%s", body)
		}
	}
	retained, err := floatingips.Get(ctx, client, first.ID).Extract()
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
		{"description=" + url.QueryEscape(literal) + "&description=other&id=" + first.ID + "&status=ACTIVE&router_id=" + resources.routerID, []string{first.ID}},
		{"description=" + url.QueryEscape(literal) + "&description=other&status=DOWN&floating_network_id=" + resources.externalNetworkID, []string{other.ID}},
		{"description=" + url.QueryEscape(literal) + "&port_id=" + resources.portID + "&fixed_ip_address=" + resources.fixedIP, []string{first.ID}},
		{"description=&status=DOWN", []string{empty.ID}},
		{"description=other&router_id=" + resources.routerID, []string{}},
		{"floating_network_id=" + resources.externalNetworkID, []string{first.ID, other.ID, empty.ID}},
	} {
		status, headers, body := request(t, instance, http.MethodGet, floatingIPsPath+"?"+filter.query, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var listed struct {
			FloatingIPs []floatingips.FloatingIP `json:"floatingips"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		require.NotNil(t, listed.FloatingIPs)
		ids := make([]string, len(listed.FloatingIPs))
		for i, floatingIP := range listed.FloatingIPs {
			ids[i] = floatingIP.ID
			if floatingIP.ID == first.ID {
				assert.Equal(t, *first, floatingIP)
			}
		}
		assert.ElementsMatch(t, filter.want, ids, "%s", filter.query)
	}
	for _, key := range []string{"project_id", "tenant_id"} {
		status, _, body := request(t, instance, http.MethodGet,
			floatingIPsPath+"?description="+url.QueryEscape(literal)+"&"+key+"="+first.ProjectID, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var listed struct {
			FloatingIPs []floatingips.FloatingIP `json:"floatingips"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		assert.Equal(t, []floatingips.FloatingIP{*first}, listed.FloatingIPs)
	}
}

func TestNeutronFloatingIPDescriptionPaginationPreservesRepeatedFilters(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := newBootClients(t, instance).network
	const literal = "page%2F+ description"
	want := map[string]string{}
	for _, description := range []string{literal, "", "unmatched"} {
		created, err := floatingips.Create(t.Context(), client,
			floatingips.CreateOpts{FloatingNetworkID: externalNetworkID, Description: description}).Extract()
		require.NoError(t, err)
		if description != "unmatched" {
			want[created.ID] = description
		}
	}
	query := url.Values{
		"description": {literal, ""}, "status": {"DOWN"},
		"floating_network_id": {externalNetworkID}, "limit": {"1"},
	}
	type descriptionPage struct {
		FloatingIPs []floatingips.FloatingIP `json:"floatingips"`
		Links       []portPageLink           `json:"floatingips_links"`
	}
	read := func(rawQuery string) descriptionPage {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, floatingIPsPath+"?"+rawQuery, "",
			map[string]string{"X-Auth-Token": provider.Token()})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page descriptionPage
		require.NoError(t, json.Unmarshal(body, &page))
		require.Len(t, page.FloatingIPs, 1)
		for _, floatingIP := range page.FloatingIPs {
			require.Contains(t, want, floatingIP.ID)
			assert.Equal(t, want[floatingIP.ID], floatingIP.Description)
			assert.Equal(t, externalNetworkID, floatingIP.FloatingNetworkID)
			assert.Equal(t, "DOWN", floatingIP.Status)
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
		assert.Equal(t, instance.URL+floatingIPsPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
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
	next := link(first, "next", first.FloatingIPs[0].ID)
	second := read(next.RawQuery)
	assert.NotEqual(t, first.FloatingIPs[0].ID, second.FloatingIPs[0].ID)
	assert.Equal(t, want, map[string]string{
		first.FloatingIPs[0].ID: first.FloatingIPs[0].Description, second.FloatingIPs[0].ID: second.FloatingIPs[0].Description,
	})
	previous := link(second, "previous", second.FloatingIPs[0].ID)
	revisited := read(previous.RawQuery)
	assert.Equal(t, first.FloatingIPs, revisited.FloatingIPs)
}

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/validators/__init__.py#L318-L337
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/attributes.py#L208-L237
func TestNeutronFloatingIPDescriptionValidationPreservesLeases(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	client, ctx := resources.service, t.Context()
	baseline, err := floatingips.Create(ctx, client, floatingips.CreateOpts{FloatingNetworkID: resources.externalNetworkID}).Extract()
	require.NoError(t, err)
	port, err := ports.Get(ctx, client, resources.portID).Extract()
	require.NoError(t, err)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	path := floatingIPsPath + "/" + baseline.ID
	readState := func() [2]string {
		t.Helper()
		var state [2]string
		for i, path := range []string{floatingIPsPath, portsPath} {
			status, _, body := request(t, instance, http.MethodGet, path, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			state[i] = string(body)
		}
		return state
	}
	initial := readState()
	status, headers, body := request(t, instance, http.MethodGet, path, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	var wire struct {
		FloatingIP map[string]json.RawMessage `json:"floatingip"`
	}
	require.NoError(t, json.Unmarshal(body, &wire))
	require.Contains(t, wire.FloatingIP, "description")
	assert.JSONEq(t, `""`, string(wire.FloatingIP["description"]))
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
			for _, operation := range []struct{ method, path, fields string }{
				{http.MethodPost, floatingIPsPath, fmt.Sprintf(`"floating_network_id":%q,"subnet_id":%q,`, resources.externalNetworkID, externalSubnetID)},
				{http.MethodPut, path, ""},
			} {
				payload := fmt.Sprintf(`{"floatingip":{%s"port_id":%q,"description":%s}}`, operation.fields, resources.portID, invalid.value)
				status, headers, body := request(t, instance, operation.method, operation.path, payload, auth)
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
				requireJSON(t, headers)
				assert.JSONEq(t, expected, string(body))
				for i, current := range readState() {
					assert.JSONEq(t, initial[i], current)
				}
				current, err := floatingips.Get(ctx, client, baseline.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, baseline, current)
			}
			candidate, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
				FloatingNetworkID: resources.externalNetworkID, PortID: resources.portID,
			}).Extract()
			require.NoError(t, err)
			assert.Equal(t, "203.0.113.4", candidate.FloatingIP)
			require.NoError(t, floatingips.Delete(ctx, client, candidate.ID).ExtractErr())
			currentPort, err := ports.Get(ctx, client, resources.portID).Extract()
			require.NoError(t, err)
			assert.Equal(t, port, currentPort)
		})
	}
	atLimit := strings.Repeat("한", 255)
	status, headers, body = request(t, instance, http.MethodPost, floatingIPsPath,
		fmt.Sprintf(`{"floatingip":{"floating_network_id":%q,"description":%q}}`, resources.externalNetworkID, atLimit), auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	requireJSON(t, headers)
	var response struct {
		FloatingIP floatingips.FloatingIP `json:"floatingip"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	assert.Equal(t, atLimit, response.FloatingIP.Description)
	for _, description := range []string{atLimit, strings.Repeat("e\u0301", 127) + " ", " \t설명%2F+\n ", ""} {
		status, headers, body := request(t, instance, http.MethodPut, path,
			fmt.Sprintf(`{"floatingip":{"description":%q}}`, description), auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		require.NoError(t, json.Unmarshal(body, &response))
		want := *baseline
		want.Description = description
		assert.Equal(t, withoutRevisionState(want), withoutRevisionState(response.FloatingIP))
		current, err := floatingips.Get(ctx, client, baseline.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(current))
	}
}
