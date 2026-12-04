package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/netaddr/netaddr/blob/85a7b25304732785ddee31be3a644a77a243a978/netaddr/strategy/eui48.py#L116-L193
// https://github.com/netaddr/netaddr/blob/85a7b25304732785ddee31be3a644a77a243a978/netaddr/eui/__init__.py#L404-L422
func TestGophercloudFiltersEquivalentPortMACsWithoutConsumingParentFailure(t *testing.T) {
	f := createPortStatusFixtures(t)
	parent, err := networks.Get(t.Context(), f.client, f.first.NetworkID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/network/networks/"+parent.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, variant := range portMACQueryVariants(t, f.first.MACAddress) {
		t.Run(variant.name, func(t *testing.T) {
			pages, err := ports.List(f.client, ports.ListOpts{MACAddress: variant.value}).AllPages(t.Context())
			require.NoError(t, err)
			listed, err := ports.ExtractPorts(pages)
			require.NoError(t, err)
			assert.Equal(t, []ports.Port{f.first}, listed)
		})
	}
	_, err = networks.Get(t.Context(), f.client, parent.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(t.Context(), f.client, parent.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, parent, recovered)
	current, err := ports.Get(t.Context(), f.client, f.first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.first, current)
}

func TestNeutronPortMACFiltersNormalizeValuesAndPreservePaginationQueries(t *testing.T) {
	f := createPortStatusFixtures(t)
	read := func(t *testing.T, token string, query url.Values) ([]ports.Port, []portPageLink) {
		t.Helper()
		status, headers, body := request(t, f.instance, http.MethodGet, portsPath+"?"+query.Encode(), "",
			map[string]string{"X-Auth-Token": token})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page struct {
			Ports []ports.Port   `json:"ports"`
			Links []portPageLink `json:"ports_links"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Ports)
		return page.Ports, page.Links
	}
	firstUpper := strings.ToUpper(f.first.MACAddress)
	spareHyphen := strings.ReplaceAll(f.spare.MACAddress, ":", "-")
	mixed := []string{firstUpper, spareHyphen, f.foreign.MACAddress}
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []ports.Port
	}{
		{"normalized OR", url.Values{"mac_address": mixed}, f.primaryToken, []ports.Port{f.first, f.spare}},
		{"second project", url.Values{"mac_address": mixed}, f.secondaryToken, []ports.Port{f.foreign}},
		{
			"other selectors AND", url.Values{
				"mac_address": mixed, "project_id": {f.first.ProjectID}, "tenant_id": {f.first.ProjectID},
				"status": {"DOWN"}, "name": {f.first.Name}, "description": {f.first.Description},
				"admin_state_up": {"true"}, "network_id": {f.first.NetworkID},
				"fixed_ips": {"ip_address=" + f.first.FixedIPs[0].IPAddress}, "tags": {"selected"},
			}, f.primaryToken, []ports.Port{f.first},
		},
		{
			"foreign MAC hidden", url.Values{"mac_address": {f.foreign.MACAddress}},
			f.primaryToken, []ports.Port{},
		},
		{
			"foreign owner", url.Values{"mac_address": {firstUpper}, "project_id": {f.foreign.ProjectID}},
			f.primaryToken, []ports.Port{},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			listed, _ := read(t, test.token, test.query)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	for _, literal := range []string{"", "not-a-mac", "literal%2F+ MAC", strings.Repeat("한", 256)} {
		listed, _ := read(t, f.primaryToken, url.Values{"mac_address": {literal}})
		assert.Empty(t, listed)
		listed, _ = read(t, f.primaryToken, url.Values{"mac_address": {literal, firstUpper}})
		assert.Equal(t, []ports.Port{f.first}, listed)
	}
	query := url.Values{
		"mac_address": append(append([]string{}, mixed...), "", "literal%2F+ MAC"),
		"project_id":  {f.foreign.ProjectID, f.first.ProjectID},
		"tenant_id":   {f.first.ProjectID, f.foreign.ProjectID}, "limit": {"1"},
	}
	checkLink := func(links []portPageLink, rel, marker string) url.Values {
		t.Helper()
		require.Len(t, links, 2)
		assert.Equal(t, "next", links[0].Rel)
		assert.Equal(t, "previous", links[1].Rel)
		href := links[0].Href
		if rel == "previous" {
			href = links[1].Href
		}
		parsed, err := url.Parse(href)
		require.NoError(t, err)
		assert.Equal(t, f.instance.URL+portsPath, parsed.Scheme+"://"+parsed.Host+parsed.Path)
		expected, err := url.ParseQuery(query.Encode())
		require.NoError(t, err)
		expected.Set("marker", marker)
		if rel == "previous" {
			expected.Set("page_reverse", "True")
		}
		assert.Equal(t, expected, parsed.Query())
		return parsed.Query()
	}

	first, links := read(t, f.primaryToken, query)
	require.Len(t, first, 1)
	second, links := read(t, f.primaryToken, checkLink(links, "next", first[0].ID))
	require.Len(t, second, 1)
	assert.ElementsMatch(t, []ports.Port{f.first, f.spare},
		append(append([]ports.Port{}, first...), second...))
	revisited, _ := read(t, f.primaryToken, checkLink(links, "previous", second[0].ID))
	assert.Equal(t, first, revisited)
}

type portMACQueryVariant struct{ name, value string }

func portMACQueryVariants(t *testing.T, canonical string) []portMACQueryVariant {
	t.Helper()
	hex := strings.ReplaceAll(canonical, ":", "")
	require.Len(t, hex, 12)
	decimal, err := strconv.ParseUint(hex, 16, 48)
	require.NoError(t, err)
	variants := []portMACQueryVariant{
		{"canonical", canonical},
		{"uppercase colon", strings.ToUpper(canonical)},
		{"hyphen octets", strings.ReplaceAll(canonical, ":", "-")},
		{"bare hexadecimal", hex},
		{"eleven hexadecimal digits", strings.TrimPrefix(hex, "0")},
		{"ASCII decimal", "+" + strconv.FormatUint(decimal, 10)},
	}
	for _, group := range []struct {
		name, separator string
		width           int
	}{
		{"Cisco words", ".", 4}, {"colon words", ":", 4}, {"hyphen words", "-", 4},
		{"colon double words", ":", 6}, {"hyphen double words", "-", 6},
	} {
		words := []string{}
		for i := 0; i < len(hex); i += group.width {
			words = append(words, hex[i:i+group.width])
		}
		variants = append(variants, portMACQueryVariant{group.name, strings.Join(words, group.separator)})
	}
	// Generated port MACs begin with 02, making the short-octet form observable.
	require.True(t, strings.HasPrefix(canonical, "02:"))
	variants = append(variants,
		portMACQueryVariant{"short colon octet", strings.TrimPrefix(canonical, "0")},
		portMACQueryVariant{"short hyphen octet", strings.ReplaceAll(strings.TrimPrefix(canonical, "0"), ":", "-")},
		portMACQueryVariant{"short colon word", strings.TrimPrefix(hex[:4], "0") + ":" + hex[4:8] + ":" + hex[8:]},
		portMACQueryVariant{"five digit colon group", strings.TrimPrefix(hex[:6], "0") + ":" + hex[6:]})
	return variants
}
