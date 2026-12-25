package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Without a requested network, Nova chooses among all networks that the
// project owns, and an external one needs an administrator.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L417-L457
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L581-L591
func TestNovaChoosesAnOwnedExternalNetworkWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	admin := issueAdminToken(t, instance, "").ID
	member := clients.compute.Token()
	status, body := networkPolicySend(t, instance, http.MethodPut, networksPath+"/"+fixtureNetworkID,
		`{"network":{"router:external":true}}`, admin)
	require.Equal(t, http.StatusOK, status, "%s", body)

	boot := func(token string) (string, string) {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, token, "2.1", http.MethodPost, "/servers",
			`{"server":{"name":"web","flavorRef":"1","imageRef":"`+fixtureImageID+`"}}`)
		require.Equal(t, http.StatusAccepted, status, "%s", body)
		var created struct {
			Server struct {
				ID string `json:"id"`
			} `json:"server"`
		}
		require.NoError(t, json.Unmarshal(body, &created))
		for {
			_, _, body = computeVersionCall(t, instance, token, "2.1", http.MethodGet, "/servers/"+created.Server.ID, "")
			var shown struct {
				Server struct {
					Status    string                     `json:"status"`
					Addresses map[string]json.RawMessage `json:"addresses"`
				} `json:"server"`
			}
			require.NoError(t, json.Unmarshal(body, &shown), "%s", body)
			if shown.Server.Status == "BUILD" {
				continue
			}
			for name := range shown.Server.Addresses {
				return shown.Server.Status, name
			}
			return shown.Server.Status, ""
		}
	}

	adminStatus, adminNetwork := boot(admin)
	memberStatus, memberNetwork := boot(member)

	assert.Equal(t, []string{"ACTIVE", "public"}, []string{adminStatus, adminNetwork})
	assert.Equal(t, []string{"ERROR", ""}, []string{memberStatus, memberNetwork})
}
