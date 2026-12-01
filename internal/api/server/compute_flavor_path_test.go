package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/flavors.py#L181-L196
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/views/flavors.py#L43-L62
func TestNovaFlavorDetailDecodesFlavorIDOnce(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	for _, projectPrefix := range []string{"", "/" + tokenProjectID(t, provider)} {
		prefix := computePath + projectPrefix
		for _, id := range []string{"1", "2"} {
			t.Run("prefix "+projectPrefix+" flavor "+id, func(t *testing.T) {
				canonicalPath := prefix + "/flavors/" + id
				status, _, canonical := request(t, instance, http.MethodGet, canonicalPath, "", auth)
				require.Equal(t, http.StatusOK, status, "%s", canonical)
				escapedPath := prefix + "/flavors/" + fmt.Sprintf("%%%02x", id[0])

				status, headers, body := request(t, instance, http.MethodGet, escapedPath, "", auth)

				require.Equal(t, http.StatusOK, status, "%s", body)
				requireJSON(t, headers)
				assert.JSONEq(t, string(canonical), string(body))
				var response struct {
					Flavor struct {
						ID    string `json:"id"`
						Links []struct {
							Rel  string `json:"rel"`
							Href string `json:"href"`
						} `json:"links"`
					} `json:"flavor"`
				}
				require.NoError(t, json.Unmarshal(body, &response))
				assert.Equal(t, id, response.Flavor.ID)
				links := map[string]string{}
				for _, link := range response.Flavor.Links {
					links[link.Rel] = link.Href
				}
				assert.Equal(t, map[string]string{
					"self":     instance.URL + canonicalPath,
					"bookmark": instance.URL + "/compute" + projectPrefix + "/flavors/" + id,
				}, links)
			})
		}
		status, headers, body := request(t, instance, http.MethodGet, prefix+"/flavors/%2531", "", auth)
		requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
	}
	for _, id := range []string{"1", "%31", "%2531"} {
		status, headers, body := request(t, instance, http.MethodGet, computePath+"/flavors/"+id, "",
			map[string]string{"X-Auth-Token": unscoped.Token()})
		requireNovaFault(t, http.StatusForbidden, "forbidden", status, headers, body)
	}
}

func TestGophercloudReadsEscapedFlavorID(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)

	flavor, err := flavors.Get(t.Context(), clients.compute, "%31").Extract()

	require.NoError(t, err)
	assert.Equal(t, "1", flavor.ID)
	assert.Equal(t, "m1.tiny", flavor.Name)
}
