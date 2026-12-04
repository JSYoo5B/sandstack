package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudManagesSubnetWithEscapedID(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	network, err := networks.Create(ctx, clients.network, networks.CreateOpts{Name: "subnet-path"}).Extract()
	require.NoError(t, err)
	created, err := subnets.Create(ctx, clients.network, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "10.94.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	escaped := fmt.Sprintf("%%%02x%s", created.ID[0], created.ID[1:])

	baseline, err := subnets.Get(ctx, clients.network, escaped).Extract()

	require.NoError(t, err)
	assert.Equal(t, created, baseline)
	userPort, err := ports.Create(ctx, clients.network, ports.CreateOpts{NetworkID: network.ID}).Extract()
	require.NoError(t, err)
	assert.Equal(t, []ports.IP{{SubnetID: created.ID, IPAddress: "10.94.0.2"}}, userPort.FixedIPs)
	name, disabled := "literal%31-subnet", false
	updated, err := subnets.Update(ctx, clients.network, escaped, subnets.UpdateOpts{Name: &name, EnableDHCP: &disabled}).Extract()
	require.NoError(t, err)
	want := *baseline
	want.Name, want.EnableDHCP = name, false
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	observedPort, err := ports.Get(ctx, clients.network, userPort.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, userPort, observedPort)
	err = subnets.Delete(ctx, clients.network, escaped).ExtractErr()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	unchanged, err := subnets.Get(ctx, clients.network, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, updated, unchanged)
	require.NoError(t, ports.Delete(ctx, clients.network, userPort.ID).ExtractErr())

	require.NoError(t, subnets.Delete(ctx, clients.network, escaped).ExtractErr())

	_, err = subnets.Get(ctx, clients.network, created.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/db_base_plugin_v2.py#L1016-L1139
// https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/db_base_plugin_v2.py#L1143-L1217
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/subnet.py#L42-L60
func TestNeutronSubnetRoutesDecodeIDOnce(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			provider, second := authenticate(t, instance), authenticateSecond(t, instance)
			clients := newBootClients(t, instance)
			created, err := subnets.Create(t.Context(), clients.network, subnets.CreateOpts{
				NetworkID: fixtureNetworkID, CIDR: "10.95.0.0/24", IPVersion: gophercloud.IPv4, Name: "before",
			}).Extract()
			require.NoError(t, err)
			escaped := fmt.Sprintf("%%%02x%s", created.ID[0], created.ID[1:])
			canonical, encoded := subnetsPath+"/"+created.ID, subnetsPath+"/"+escaped
			auth := map[string]string{"X-Auth-Token": provider.Token()}
			payload, code := "", http.StatusOK
			if method == http.MethodPut {
				payload = `{"subnet":{"name":"wire%31-subnet","enable_dhcp":false}}`
			}
			if method == http.MethodDelete {
				code = http.StatusNoContent
			}
			unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
			for _, denied := range []struct {
				path, token string
				status      int
			}{
				{encoded, "", http.StatusUnauthorized},
				{encoded, "invalid-token", http.StatusUnauthorized},
				{subnetsPath + "/%25" + escaped[1:], provider.Token(), http.StatusNotFound},
			} {
				status, _, body := request(t, instance, method, denied.path, payload, map[string]string{"X-Auth-Token": denied.token})
				require.Equal(t, denied.status, status, "%s", body)
			}
			foreignCode, unscopedCode := http.StatusNotFound, http.StatusForbidden
			if method == http.MethodGet {
				foreignCode, unscopedCode = http.StatusNotFound, http.StatusNotFound
			}
			for _, denied := range []struct {
				token  string
				status int
			}{
				{second.Token(), foreignCode}, {unscoped.Token(), unscopedCode},
			} {
				for _, path := range []string{canonical, encoded} {
					status, _, body := request(t, instance, method, path, payload, map[string]string{"X-Auth-Token": denied.token})
					require.Equal(t, denied.status, status, "%s", body)
				}
			}
			if method == http.MethodPut {
				status, _, body := request(t, instance, method, encoded,
					fmt.Sprintf(`{"subnet":{"network_id":%q}}`, "%64"+fixtureNetworkID[1:]), auth)
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
				status, _, body = request(t, instance, http.MethodPost, subnetsPath,
					fmt.Sprintf(`{"subnet":{"network_id":%q,"cidr":"10.96.0.0/24","ip_version":4}}`,
						fmt.Sprintf("%%%02x%s", fixtureNetworkID[0], fixtureNetworkID[1:])), auth)
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
			}
			if method == http.MethodDelete {
				status, _, body := request(t, instance, method, encoded, `{}`, auth)
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
			}
			status, _, baseline := request(t, instance, http.MethodGet, canonical, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", baseline)

			status, headers, body := request(t, instance, method, encoded, payload, auth)

			require.Equal(t, code, status, "%s", body)
			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			if method == http.MethodDelete {
				assert.Empty(t, body)
				status, _, body = request(t, instance, http.MethodGet, canonical, "", auth)
				require.Equal(t, http.StatusNotFound, status, "%s", body)
				assert.JSONEq(t, fmt.Sprintf(`{"NeutronError":{"type":"SubnetNotFound","message":%q,"detail":""}}`,
					"Subnet "+created.ID+" could not be found."), string(body))
				return
			}
			requireJSON(t, headers)
			if method == http.MethodGet {
				assert.JSONEq(t, string(baseline), string(body))
				return
			}
			var updated struct {
				Subnet wireSubnet `json:"subnet"`
			}
			require.NoError(t, json.Unmarshal(body, &updated))
			assert.Equal(t, created.ID, updated.Subnet.ID)
			assert.Equal(t, fixtureNetworkID, updated.Subnet.NetworkID)
			assert.Equal(t, "wire%31-subnet", updated.Subnet.Name)
			require.NotNil(t, updated.Subnet.EnableDHCP)
			assert.False(t, *updated.Subnet.EnableDHCP)
		})
	}
}

func TestNeutronEscapedSubnetReadPreservesExternalVisibility(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	escaped := fmt.Sprintf("%%%02x%s", externalSubnetID[0], externalSubnetID[1:])
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	status, _, expected := request(t, instance, http.MethodGet, subnetsPath+"/"+externalSubnetID, "",
		map[string]string{"X-Auth-Token": provider.Token()})
	require.Equal(t, http.StatusOK, status, "%s", expected)
	status, _, body := request(t, instance, http.MethodGet, subnetsPath+"/"+escaped, "",
		map[string]string{"X-Auth-Token": unscoped.Token()})
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, string(expected), string(body))
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		payload := ""
		if method == http.MethodPut {
			payload = `{"subnet":{"name":"denied"}}`
		}
		status, _, body := request(t, instance, method, subnetsPath+"/"+escaped, payload,
			map[string]string{"X-Auth-Token": provider.Token()})
		require.Equal(t, http.StatusForbidden, status, "%s", body)
	}
}
