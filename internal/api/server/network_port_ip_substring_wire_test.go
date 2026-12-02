package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/be191840c3d7a746ed33717b74fad1d57cbbbe6b/neutron/plugins/ml2/plugin.py#L2617-L2626
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/converters.py#L118-L148
func TestPortIPSubstringWireWildcardsWhitespaceAndPageQueries(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	ids := make(map[string]string)
	for _, address := range []string{"10.66.0.10", "10.66.0.11", "10.66.0.20"} {
		created, err := ports.Create(t.Context(), resources.service, ports.CreateOpts{
			NetworkID: resources.networkID,
			FixedIPs:  []ports.IP{{SubnetID: resources.subnetID, IPAddress: address}},
		}).Extract()
		require.NoError(t, err)
		ids[address] = created.ID
	}
	addressless, err := ports.Create(t.Context(), resources.service, ports.CreateOpts{
		NetworkID: resources.networkID, FixedIPs: []ports.IP{},
	}).Extract()
	require.NoError(t, err)
	type pageBody struct {
		Ports []struct {
			ID string `json:"id"`
		} `json:"ports"`
		Links []struct {
			Href string `json:"href"`
			Rel  string `json:"rel"`
		} `json:"ports_links"`
	}
	read := func(path, token string) pageBody {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, path, "",
			map[string]string{"X-Auth-Token": token})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page pageBody
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Ports)
		return page
	}
	pageIDs := func(page pageBody) []string {
		result := make([]string, 0, len(page.Ports))
		for _, port := range page.Ports {
			result = append(result, port.ID)
		}
		return result
	}
	a, b, c := ids["10.66.0.10"], ids["10.66.0.11"], ids["10.66.0.20"]
	for _, test := range []struct {
		name    string
		filters []string
		want    []string
	}{
		{"prefix", []string{"ip_address_substr=10.66.0.1"}, []string{a, b}},
		{"infix", []string{"ip_address_substr=66.0.2"}, []string{c}},
		{"percent", []string{"ip_address_substr=10.%0.1%"}, []string{a, b}},
		{"underscore", []string{"ip_address_substr=10.66.0.1_"}, []string{a, b}},
		{"empty selects allocated only", []string{"ip_address_substr="}, []string{a, b, c}},
		{"percent selects allocated only", []string{"ip_address_substr=%"}, []string{a, b, c}},
		{"dots remain literal", []string{"ip_address_substr=66x0"}, []string{}},
		{"repeated alternatives", []string{"ip_address_substr=0.10", "ip_address_substr=0.20"}, []string{a, c}},
		{"first equals only", []string{"ip_address_substr=0=10"}, []string{}},
		{"Python whitespace", []string{"\x1cip_address_substr\x1d=\x1e10.66.0.1\x1f"}, []string{a, b}},
		{"exact IP conjunction", []string{"ip_address_substr=0.1", "ip_address=10.66.0.11"}, []string{b}},
		{"subnet conjunction", []string{"ip_address_substr=0.1", "subnet_id=" + missingNetworkMarker}, []string{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			query := url.Values{"network_id": {resources.networkID}, "fixed_ips": test.filters}
			page := read(portsPath+"?"+query.Encode(), provider.Token())
			assert.ElementsMatch(t, test.want, pageIDs(page))
			assert.NotContains(t, pageIDs(page), addressless.ID)
		})
	}
	query := url.Values{
		"network_id": {resources.networkID}, "limit": {"1"},
		"fixed_ips": {"ip_address_substr=10.66.0.1", "ip_address_substr=10.66.0.1", "subnet_id=" + resources.subnetID},
	}
	path := portsPath + "?" + query.Encode()
	all := []string{}
	for attempt := 0; ; attempt++ {
		require.Less(t, attempt, 4, "pagination must terminate")
		page := read(path, provider.Token())
		all = append(all, pageIDs(page)...)
		path = ""
		for _, link := range page.Links {
			u, err := url.Parse(link.Href)
			require.NoError(t, err)
			assert.Equal(t, query["fixed_ips"], u.Query()["fixed_ips"])
			assert.Equal(t, query["network_id"], u.Query()["network_id"])
			if link.Rel == "next" {
				require.Len(t, page.Ports, 1)
				assert.Equal(t, page.Ports[0].ID, u.Query().Get("marker"))
				path = u.RequestURI()
			}
		}
		if path == "" {
			break
		}
	}
	assert.ElementsMatch(t, []string{a, b}, all)
	assert.Empty(t, read(portsPath+"?"+query.Encode(), second.Token()).Ports)
	query.Set("fixed_ips", `ip_address_substr=10\.66`)
	status, _, body := request(t, instance, http.MethodGet, portsPath+"?"+query.Encode(), "",
		map[string]string{"X-Auth-Token": provider.Token()})
	assert.Equal(t, http.StatusBadRequest, status)
	assertPortNeutronError(t, body, "BadRequest")
	assert.Contains(t, string(body), "Fixed IP substring filters do not support backslash escaping.")
}
