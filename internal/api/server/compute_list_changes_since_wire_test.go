package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/db/main/api.py#L1608-L1631
// https://github.com/micktwomey/pyiso8601/blob/c147acc8952bf279a38d5cab1f80be71735a10cf/iso8601/iso8601.py#L135-L149
func TestNovaChangesSinceWireInclusiveMicrosecondsOffsetsAndPageQueries(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	a := bootImageServer(t, clients.compute, "since-wire-first", fixtureImageID)
	b := bootImageServer(t, clients.compute, "since-wire-last", fixtureImageID)
	first, err := servers.Get(t.Context(), clients.compute, a).Extract()
	require.NoError(t, err)
	last, err := servers.Get(t.Context(), clients.compute, b).Extract()
	require.NoError(t, err)
	lastMicrosecond := last.Updated.UTC().Truncate(time.Microsecond)
	require.True(t, first.Updated.Before(lastMicrosecond))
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
			return url.Values{"name": {"^since-wire-"}, "status": {"ACTIVE"}}
		}
		query := base()
		assert.Equal(t, []string{b, a}, ids(read(query)))
		for _, checkpoint := range []string{
			lastMicrosecond.Format(time.RFC3339Nano),
			lastMicrosecond.Add(999 * time.Nanosecond).Format(time.RFC3339Nano),
			lastMicrosecond.In(time.FixedZone("offset", 9*60*60)).Format(time.RFC3339Nano),
		} {
			query.Set("changes-since", checkpoint)
			assert.Equal(t, []string{b}, ids(read(query)), checkpoint)
		}
		query.Set("changes-since", lastMicrosecond.Add(time.Microsecond).Format(time.RFC3339Nano))
		assert.Empty(t, read(query).Servers)
		checkpoint := first.Updated.UTC().In(time.FixedZone("offset", -5*60*60)).Format(time.RFC3339Nano)
		query.Set("changes-since", checkpoint)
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
			assert.Equal(t, []string{checkpoint}, next.Query()["changes-since"])
			assert.Equal(t, path, next.Path)
			require.Len(t, page.Servers, 1)
			assert.Equal(t, ids(page)[0], next.Query().Get("marker"))
			query = next.Query()
		}
		assert.Equal(t, []string{b, a}, all)
		for _, test := range []struct{ value, want string }{
			{"", "Invalid input for query parameters changes-since. Value: . '' is not a 'date-time'"},
			{"bad", "Invalid input for query parameters changes-since. Value: bad. 'bad' is not a 'date-time'"},
		} {
			query = url.Values{"changes-since": {test.value}, "flavor": {"unknown"}}
			status, headers, body := request(t, instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
			requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
			var fault struct {
				BadRequest struct{ Message string } `json:"badRequest"`
			}
			require.NoError(t, json.Unmarshal(body, &fault))
			assert.Equal(t, test.want, fault.BadRequest.Message)
		}
		for _, unsupported := range []string{"2026-01-02", "2026-01-02T03:04:05", "2026-01-02T03:04:05,1Z", "0000-01-01T00:00:00Z", "2026-01-02T03:04:05+24:00"} {
			query = url.Values{"changes-since": {unsupported}}
			status, headers, body := request(t, instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
			requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
		}
		query = url.Values{"changes-since": {checkpoint, checkpoint}}
		status, headers, body := request(t, instance, http.MethodGet, path+"?"+query.Encode(), "", auth)
		requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
	}
}
