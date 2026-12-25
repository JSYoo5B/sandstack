package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/instance_list.py#L27-L87
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/common.py#L367-L445
func TestNovaPageWirePreservesURLModeFiltersAndGlobalMarkerAnchors(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	ownFixtureImage(t, instance)
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	provider := clients.compute.ProviderClient
	a := bootImageServer(t, clients.compute, "wire-pager-a", fixtureImageID)
	anchor := bootImageServer(t, clients.compute, "excluded-marker", fixtureImageID)
	image := imageClients(t, provider)[0]
	_, err := images.Update(t.Context(), image, fixtureImageID, images.UpdateOpts{
		images.UpdateVisibility{Visibility: images.ImageVisibilityCommunity},
	}).Extract()
	require.NoError(t, err)
	second := authenticateSecond(t, instance)
	foreignNetwork, err := openstack.NewNetworkV2(second, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	network, err := networks.Create(t.Context(), foreignNetwork, networks.CreateOpts{Name: "foreign marker network"}).Extract()
	require.NoError(t, err)
	_, err = subnets.Create(t.Context(), foreignNetwork, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "10.21.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	foreignCompute, err := openstack.NewComputeV2(second, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	foreign := bootImageServer(t, foreignCompute, "wire-pager-foreign", fixtureImageID)
	b, c := bootImageServer(t, clients.compute, "wire-pager-b", fixtureImageID),
		bootImageServer(t, clients.compute, "wire-pager-c", fixtureImageID)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	projectID := routerProjectID(t, provider)
	for _, prefix := range []string{"", "/" + projectID} {
		for _, detailed := range []bool{false, true} {
			path := computePath + prefix + "/servers"
			if detailed {
				path += "/detail"
			}
			type pageBody struct {
				Servers []map[string]json.RawMessage `json:"servers"`
				Links   []gophercloud.Link           `json:"servers_links"`
			}
			read := func(query url.Values) pageBody {
				t.Helper()
				status, headers, body := request(t, instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
				require.Equal(t, http.StatusOK, status, "%s", body)
				requireJSON(t, headers)
				var page pageBody
				require.NoError(t, json.Unmarshal(body, &page))
				require.NotNil(t, page.Servers)
				for _, fields := range page.Servers {
					if detailed {
						assert.JSONEq(t, `"`+projectID+`"`, string(fields["tenant_id"]))
						assert.JSONEq(t, `"ACTIVE"`, string(fields["status"]))
						assert.Contains(t, fields, "OS-DCF:diskConfig")
					} else {
						assert.Len(t, fields, 3, "basic view retains only ID/name/links")
						assert.Contains(t, fields, "name")
						assert.Contains(t, fields, "links")
					}
				}
				return page
			}
			ids := func(page pageBody) []string {
				result := make([]string, 0, len(page.Servers))
				for _, fields := range page.Servers {
					var id string
					require.NoError(t, json.Unmarshal(fields["id"], &id))
					result = append(result, id)
				}
				return result
			}
			query := url.Values{"name": {"^wire-pager-"}, "status": {"ACTIVE"}, "limit": {"1"}}
			all := []string{}
			for attempt := 0; ; attempt++ {
				require.Less(t, attempt, 5, "pagination must terminate")
				page := read(query)
				all = append(all, ids(page)...)
				if len(page.Links) == 0 {
					break
				}
				require.Len(t, page.Links, 1)
				assert.Equal(t, "next", page.Links[0].Rel)
				next, err := url.Parse(page.Links[0].Href)
				require.NoError(t, err)
				assert.Equal(t, instance.URL, next.Scheme+"://"+next.Host)
				assert.Equal(t, path, next.Path)
				assert.Equal(t, "^wire-pager-", next.Query().Get("name"))
				assert.Equal(t, "ACTIVE", next.Query().Get("status"))
				assert.Equal(t, "1", next.Query().Get("limit"))
				require.Len(t, page.Servers, 1)
				assert.Equal(t, ids(page)[0], next.Query().Get("marker"))
				query = next.Query()
			}
			assert.Equal(t, []string{c, b, a}, all)
			for _, marker := range []string{anchor, foreign} {
				query = url.Values{"name": {"^wire-pager-"}, "status": {"ACTIVE"}, "marker": {marker}}
				page := read(query)
				assert.Equal(t, []string{a}, ids(page), "global or filtered-out marker anchors the requesting project's records")
				assert.Empty(t, page.Links)
			}
		}
	}
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/servers.py#L351-L353
func TestNovaPageWireLimitsEmptyMarkersAndExactErrors(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	for _, detailed := range []bool{false, true} {
		path := computePath + "/" + routerProjectID(t, provider) + "/servers"
		if detailed {
			path += "/detail"
		}
		for _, limit := range []string{"0", "00"} {
			query := url.Values{"limit": {limit}, "marker": {""}}
			status, _, body := request(t, instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
			assert.Equal(t, http.StatusOK, status)
			assert.JSONEq(t, `{"servers":[]}`, string(body))
		}
		for _, limit := range []string{"1", "001", "1001", strings.Repeat("9", 80)} {
			query := url.Values{"limit": {limit}, "marker": {""}}
			status, _, body := request(t, instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			var page struct {
				Servers []struct{ ID string } `json:"servers"`
				Links   []gophercloud.Link    `json:"servers_links"`
			}
			require.NoError(t, json.Unmarshal(body, &page))
			require.Len(t, page.Servers, 1)
			assert.Equal(t, fixtureServerID, page.Servers[0].ID)
			if limit == "1001" || len(limit) == 80 {
				assert.Empty(t, page.Links)
			} else {
				require.Len(t, page.Links, 1)
				next, err := url.Parse(page.Links[0].Href)
				require.NoError(t, err)
				assert.Equal(t, limit, next.Query().Get("limit"))
			}
		}
		for _, test := range []struct {
			query url.Values
			want  string
		}{
			{url.Values{"limit": {""}}, "Invalid input for query parameters limit. Value: . '' should be non-empty"},
			{url.Values{"limit": {"1.0"}}, limitPatternFault("1.0")},
			{url.Values{"limit": {"+1"}}, limitPatternFault("+1")},
			{url.Values{"limit": {"-1"}}, limitPatternFault("-1")},
			{url.Values{"limit": {"0"}, "marker": {missingNetworkMarker}}, "marker [" + missingNetworkMarker + "] not found"},
		} {
			status, headers, body := request(t, instance, http.MethodGet, path+"?"+test.query.Encode(), "", auth)
			requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
			var fault struct {
				BadRequest struct{ Message string } `json:"badRequest"`
			}
			require.NoError(t, json.Unmarshal(body, &fault))
			assert.Equal(t, test.want, fault.BadRequest.Message)
		}
		status, _, body := request(t, instance, http.MethodGet, path+"?limit=0&limit=1", "", auth)
		assert.Equal(t, http.StatusOK, status, "%s", body)
	}
}

func limitPatternFault(value string) string {
	return "Invalid input for query parameters limit. Value: " + value + ". '" + value + "' does not match '^[0-9]*$'"
}
