package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3128-L3170
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/servers.py#L345-L367
func TestNovaFlavorFilterWireLiteralLookupErrorsAndMarkerPrecedence(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	a, b := bootImageServer(t, clients.compute, "flavor-wire-a", fixtureImageID),
		bootImageServer(t, clients.compute, "flavor-wire-b", fixtureImageID)
	large, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "flavor-wire-large", ImageRef: fixtureImageID, FlavorRef: "2",
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, large.ID, "ACTIVE")
	provider := clients.compute.ProviderClient
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	for _, detailed := range []bool{false, true} {
		path := computePath + "/" + routerProjectID(t, provider) + "/servers"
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
			if !detailed {
				for _, fields := range page.Servers {
					assert.Len(t, fields, 3)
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
		base := func() url.Values {
			return url.Values{"name": {"^flavor-wire-"}, "status": {"ACTIVE"}, "image": {fixtureImageID}}
		}
		query := base()
		assert.Equal(t, []string{large.ID, b, a}, ids(read(query)))
		query.Set("flavor", "2")
		assert.Equal(t, []string{large.ID}, ids(read(query)))
		for _, literal := range []string{"unknown", "01", "/flavors/1", instance.URL + "/compute/v2.1/flavors/1", "^1$", "1|2", " 1"} {
			query.Set("flavor", literal)
			assert.Empty(t, read(query).Servers, literal)
		}
		query.Set("flavor", "1")
		query.Set("limit", "1")
		all := []string{}
		for attempt := 0; ; attempt++ {
			require.Less(t, attempt, 4, "pagination must terminate")
			page := read(query)
			all = append(all, ids(page)...)
			if len(page.Links) == 0 {
				break
			}
			require.Len(t, page.Links, 1)
			next, err := url.Parse(page.Links[0].Href)
			require.NoError(t, err)
			assert.Equal(t, "1", next.Query().Get("flavor"))
			assert.Equal(t, fixtureImageID, next.Query().Get("image"))
			assert.Equal(t, path, next.Path)
			require.Len(t, page.Servers, 1)
			assert.Equal(t, ids(page)[0], next.Query().Get("marker"))
			query = next.Query()
		}
		assert.Equal(t, []string{b, a}, all)
		query = base()
		query.Set("flavor", "unknown")
		query.Set("marker", missingNetworkMarker)
		query.Set("limit", "0")
		page := read(query)
		assert.Empty(t, page.Servers, "unknown flavor resolves before marker lookup")
		assert.Empty(t, page.Links)
		for _, test := range []struct {
			query url.Values
			want  string
		}{
			{url.Values{"flavor": {""}}, "Invalid input for query parameters flavor. Value: . '' is not a 'regex'"},
			{url.Values{"flavor": {"["}}, "Invalid input for query parameters flavor. Value: [. '[' is not a 'regex'"},
			{url.Values{"flavor": {"1"}, "marker": {missingNetworkMarker}, "limit": {"0"}}, "marker [" + missingNetworkMarker + "] not found"},
			{url.Values{"flavor": {"unknown"}, "limit": {"-1"}}, "Invalid input received: limit must be >= 0"},
		} {
			status, headers, body := request(t, instance, http.MethodGet, path+"?"+test.query.Encode(), "", auth)
			requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
			var fault struct {
				BadRequest struct{ Message string } `json:"badRequest"`
			}
			require.NoError(t, json.Unmarshal(body, &fault))
			assert.Equal(t, test.want, fault.BadRequest.Message)
		}
		status, headers, body := request(t, instance, http.MethodGet, path+"?flavor=1&flavor=1", "", auth)
		requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
	}
}
