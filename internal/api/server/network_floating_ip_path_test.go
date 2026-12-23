package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/l3_db.py#L1446-L1509
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/l3_db.py#L1655-L1784
func TestGophercloudManagesFloatingIPWithEscapedID(t *testing.T) {
	instance := startServer(t, "")
	resources := createFloatingIPResources(t, authenticate(t, instance))
	client, ctx := resources.service, t.Context()
	created, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID, Description: "initial",
	}).Extract()
	require.NoError(t, err)
	escaped := strings.Replace(created.ID, "-", "%2D", 1)

	baseline, err := floatingips.Get(ctx, client, escaped).Extract()
	require.NoError(t, err)
	assert.Equal(t, created, baseline)
	assert.Equal(t, "DOWN", baseline.Status)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/floatingips/"+created.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	description := "literal%2D-floating-ip"

	updated, err := floatingips.Update(ctx, client, escaped, floatingips.UpdateOpts{
		PortID: &resources.portID, Description: &description,
	}).Extract()
	require.NoError(t, err)
	want := *created
	want.Description, want.PortID = description, resources.portID
	want.RouterID, want.FixedIP = resources.routerID, resources.fixedIP
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	_, err = floatingips.Get(ctx, client, escaped).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := floatingips.Get(ctx, client, escaped).Extract()
	require.NoError(t, err)
	want.Status = "ACTIVE"
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(recovered))
	canonical, err := floatingips.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, recovered, canonical)
	pages, err := floatingips.List(client, floatingips.ListOpts{ID: created.ID}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := floatingips.ExtractFloatingIPs(pages)
	require.NoError(t, err)
	assert.Equal(t, withoutRevisionState([]floatingips.FloatingIP{want}), withoutRevisionState(listed))

	empty := ""
	unbound, err := floatingips.Update(ctx, client, escaped, floatingips.UpdateOpts{PortID: &empty}).Extract()
	require.NoError(t, err)
	want.PortID, want.FixedIP, want.RouterID = "", "", ""
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(unbound))
	idle, err := floatingips.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	want.Status = "DOWN"
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(idle))
	rebound, err := floatingips.Update(ctx, client, escaped, floatingips.UpdateOpts{
		PortID: &resources.portID, FixedIP: resources.fixedIP,
	}).Extract()
	require.NoError(t, err)
	want.PortID, want.FixedIP, want.RouterID = resources.portID, resources.fixedIP, resources.routerID
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(rebound))

	require.NoError(t, floatingips.Delete(ctx, client, escaped).ExtractErr())
	_, err = floatingips.Get(ctx, client, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	reused, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID, PortID: resources.portID,
	}).Extract()
	require.NoError(t, err)
	assert.NotEqual(t, created.ID, reused.ID)
	assert.Equal(t, created.FloatingIP, reused.FloatingIP)
	assert.Equal(t, resources.portID, reused.PortID)
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/l3_db.py#L1256-L1283
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/l3_db.py#L1655-L1784
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/l3.py#L106-L148
func TestNeutronFloatingIPRoutesDecodeIDOnce(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			provider, second := authenticate(t, instance), authenticateSecond(t, instance)
			resources := createFloatingIPResources(t, provider)
			created, err := floatingips.Create(t.Context(), resources.service, floatingips.CreateOpts{
				FloatingNetworkID: resources.externalNetworkID, PortID: resources.portID,
			}).Extract()
			require.NoError(t, err)
			escaped := strings.Replace(created.ID, "-", "%2D", 1)
			canonical, encoded := floatingIPsPath+"/"+created.ID, floatingIPsPath+"/"+escaped
			auth := map[string]string{"X-Auth-Token": provider.Token()}
			payload := ""
			if method == http.MethodPut {
				payload = `{"floatingip":{"description":"wire%2D-floating-ip"}}`
			}
			unscoped := unscopedNetworkClient(t, instance.URL)
			for _, denied := range []struct {
				path, token string
				status      int
			}{
				{encoded, "", http.StatusUnauthorized},
				{encoded, "invalid-token", http.StatusUnauthorized},
				{canonical, second.Token(), http.StatusNotFound},
				{encoded, second.Token(), http.StatusNotFound},
				{encoded, unscoped.ProviderClient.Token(), http.StatusForbidden},
				{floatingIPsPath + "/" + strings.Replace(created.ID, "-", "%252D", 1), provider.Token(), http.StatusNotFound},
			} {
				status, _, body := request(t, instance, method, denied.path, payload,
					map[string]string{"X-Auth-Token": denied.token})
				require.Equal(t, denied.status, status, "%s", body)
				if denied.status == http.StatusNotFound {
					assertPortNeutronError(t, body, "FloatingIPNotFound")
				}
			}
			if method == http.MethodPut {
				status, _, body := request(t, instance, method, encoded,
					fmt.Sprintf(`{"floatingip":{"port_id":%q}}`, strings.Replace(resources.portID, "-", "%2D", 1)), auth)
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
				assertPortNeutronError(t, body, "HTTPBadRequest")
			}
			if method == http.MethodDelete {
				status, _, body := request(t, instance, method, encoded, `{}`, auth)
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
			}
			status, _, baseline := request(t, instance, http.MethodGet, canonical, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", baseline)
			var expected struct {
				FloatingIP floatingips.FloatingIP `json:"floatingip"`
			}
			require.NoError(t, json.Unmarshal(baseline, &expected))
			want := *created
			want.Status = "ACTIVE"
			assert.Equal(t, withoutRevisionState(want), withoutRevisionState(expected.FloatingIP))

			status, headers, body := request(t, instance, method, encoded, payload, auth)

			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			if method == http.MethodDelete {
				require.Equal(t, http.StatusNoContent, status, "%s", body)
				assert.Empty(t, body)
				status, _, body = request(t, instance, http.MethodGet, canonical, "", auth)
				require.Equal(t, http.StatusNotFound, status, "%s", body)
				assertPortNeutronError(t, body, "FloatingIPNotFound")
				return
			}
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			if method == http.MethodGet {
				assert.JSONEq(t, string(baseline), string(body))
				return
			}
			expected.FloatingIP.Description = "wire%2D-floating-ip"
			var updated struct {
				FloatingIP floatingips.FloatingIP `json:"floatingip"`
			}
			require.NoError(t, json.Unmarshal(body, &updated))
			assert.Equal(t, withoutRevisionState(expected), withoutRevisionState(updated))
			status, _, canonicalBody := request(t, instance, http.MethodGet, canonical, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", canonicalBody)
			assert.JSONEq(t, string(body), string(canonicalBody))
		})
	}
}
