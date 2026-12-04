package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/api/api_common.py#L126-L145
// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/api/api_common.py#L262-L276
func TestNeutronListsLinkFullPagesBothWaysInRequestOrder(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	projectID := routerProjectID(t, provider)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	status, _, body := request(t, instance, http.MethodPost, floatingIPsPath,
		fmt.Sprintf(`{"floatingip":{"floating_network_id":%q}}`, resources.externalNetworkID), auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)

	for _, tc := range []struct{ path, collection string }{
		{networksPath, "networks"},
		{subnetsPath, "subnets"},
		{portsPath, "ports"},
		{routersPath, "routers"},
		{floatingIPsPath, "floatingips"},
		{securityGroupsPath, "security_groups"},
		{securityGroupRulesPath, "security_group_rules"},
	} {
		t.Run(tc.collection, func(t *testing.T) {
			endpoint := instance.URL + tc.path
			read := func(rawQuery string) ([]string, []portPageLink) {
				t.Helper()
				status, headers, body := request(t, instance, http.MethodGet, tc.path+"?"+rawQuery, "", auth)
				require.Equal(t, http.StatusOK, status, "%s", body)
				requireJSON(t, headers)
				var page map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(body, &page))
				var items []struct {
					ID string `json:"id"`
				}
				require.NoError(t, json.Unmarshal(page[tc.collection], &items))
				ids := make([]string, len(items))
				for i, item := range items {
					ids[i] = item.ID
				}
				var links []portPageLink
				if raw, ok := page[tc.collection+"_links"]; ok {
					require.NoError(t, json.Unmarshal(raw, &links))
				}
				return ids, links
			}
			prefix := "project_id=" + projectID + "&limit=1"

			ids, links := read(prefix + "&marker=&page_reverse=False")
			require.Len(t, ids, 1)
			assert.Equal(t, []portPageLink{
				{Rel: "next", Href: endpoint + "?" + prefix + "&marker=" + ids[0]},
				{Rel: "previous", Href: endpoint + "?" + prefix + "&marker=" + ids[0] + "&page_reverse=True"},
			}, links)

			for range 20 {
				if len(ids) == 0 {
					break
				}
				require.NotEmpty(t, links)
				next, ok := strings.CutPrefix(links[0].Href, endpoint+"?")
				require.True(t, ok)
				ids, links = read(next)
			}
			require.Empty(t, ids)
			assert.Equal(t, []portPageLink{
				{Rel: "previous", Href: endpoint + "?" + prefix + "&page_reverse=True"},
			}, links)

			ids, links = read("page_reverse=True&" + prefix)
			require.Len(t, ids, 1)
			assert.Equal(t, []portPageLink{
				{Rel: "next", Href: endpoint + "?" + prefix + "&marker=" + ids[0]},
				{Rel: "previous", Href: endpoint + "?" + prefix + "&marker=" + ids[0] + "&page_reverse=True"},
			}, links)
		})
	}
}
