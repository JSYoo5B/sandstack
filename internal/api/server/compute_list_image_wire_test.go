package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3140-L3162
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/db/main/api.py#L1826-L1838
func TestNovaImageFilterWireLiteralReferencesEmptyBootAndPageQueries(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	provider := clients.compute.ProviderClient
	a, b := bootImageServer(t, clients.compute, "image-wire-a", fixtureImageID),
		bootImageServer(t, clients.compute, "image-wire-b", fixtureImageID)
	rootID := createBootableVolume(t, instance, clients.volume)
	volumeBoot, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "image-wire-volume", FlavorRef: "1",
		BlockDevice: []servers.BlockDevice{{
			SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume,
			UUID: rootID, BootIndex: 0,
		}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, volumeBoot.ID, "ACTIVE")
	imageClient := imageClients(t, provider)[0]
	baselineImage, err := images.Get(t.Context(), imageClient, fixtureImageID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+fixtureImageID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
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
					assert.Len(t, fields, 3, "basic projection stays ID/name/links")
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
		query := url.Values{"name": {"^image-wire-"}, "status": {"ACTIVE"}}
		assert.Equal(t, []string{volumeBoot.ID, b, a}, ids(read(query)), "omitted image is unrestricted")
		query.Set("image", "")
		empty := read(query)
		assert.Equal(t, []string{volumeBoot.ID}, ids(empty), "explicit empty selects the volume-backed image reference")
		if detailed {
			require.Len(t, empty.Servers, 1)
			assert.JSONEq(t, `""`, string(empty.Servers[0]["image"]))
		}
		for _, literal := range []string{
			missingNetworkMarker, "/images/" + fixtureImageID,
			instance.URL + "/image/v2/images/" + fixtureImageID,
			"eq:" + fixtureImageID, "in:" + fixtureImageID, ".*", " " + fixtureImageID,
		} {
			query.Set("image", literal)
			assert.Empty(t, read(query).Servers, literal)
		}
		query.Set("image", fixtureImageID)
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
			assert.Equal(t, path, next.Path)
			assert.Equal(t, []string{fixtureImageID}, next.Query()["image"])
			assert.Equal(t, "^image-wire-", next.Query().Get("name"))
			assert.Equal(t, "ACTIVE", next.Query().Get("status"))
			require.Len(t, page.Servers, 1)
			assert.Equal(t, ids(page)[0], next.Query().Get("marker"))
			query = next.Query()
		}
		assert.Equal(t, []string{b, a}, all)
		query = url.Values{"image": {fixtureImageID, fixtureImageID}}
		status, headers, body := request(t, instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
		requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
	}
	_, err = images.Get(t.Context(), imageClient, fixtureImageID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(t.Context(), imageClient, fixtureImageID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baselineImage, recovered)
}
