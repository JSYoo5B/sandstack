package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L1085-L1128
func TestGophercloudManagesSecurityGroupRuleWithEscapedID(t *testing.T) {
	instance := startServer(t, "")
	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	client, ctx := resources.service, t.Context()
	group, err := groups.Create(ctx, client, groups.CreateOpts{Name: "rule paths"}).Extract()
	require.NoError(t, err)
	require.Len(t, group.Rules, 2)
	created, err := rules.Create(ctx, client, rules.CreateOpts{
		SecGroupID: group.ID, Direction: rules.DirIngress, EtherType: rules.EtherType4,
		Protocol: rules.ProtocolTCP, PortRangeMin: 22, PortRangeMax: 22,
		RemoteIPPrefix: "192.0.2.7/24", Description: "literal%2D-description",
	}).Extract()
	require.NoError(t, err)
	canonical, err := rules.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, created, canonical)
	escaped := strings.Replace(created.ID, "-", "%2D", 1)

	read, err := rules.Get(ctx, client, escaped).Extract()

	require.NoError(t, err)
	assert.Equal(t, canonical, read)
	assert.Equal(t, "literal%2D-description", read.Description)
	assert.Equal(t, group.ID, read.SecGroupID)
	readGroup, err := groups.Get(ctx, client, group.ID).Extract()
	require.NoError(t, err)
	wantRules := append(append([]rules.SecGroupRule{}, group.Rules...), *created)
	assert.ElementsMatch(t, wantRules, readGroup.Rules)
	pages, err := rules.List(client, rules.ListOpts{ID: created.ID}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := rules.ExtractRules(pages)
	require.NoError(t, err)
	assert.Equal(t, []rules.SecGroupRule{*created}, listed)

	require.NoError(t, rules.Delete(ctx, client, escaped).ExtractErr())

	_, err = rules.Get(ctx, client, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	remaining, err := groups.Get(ctx, client, group.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, withoutRevisionState(group), withoutRevisionState(remaining))
	pages, err = rules.List(client, rules.ListOpts{ID: created.ID}).AllPages(ctx)
	require.NoError(t, err)
	listed, err = rules.ExtractRules(pages)
	require.NoError(t, err)
	assert.Empty(t, listed)
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L929-L963
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L1085-L1128
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L237-L283
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/standardattrdescription.py#L22-L27
func TestNeutronSecurityGroupRuleRoutesDecodeIDOnce(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			provider, second := authenticate(t, instance), authenticateSecond(t, instance)
			resources := createRouterInterfaceResources(t, provider)
			group, err := groups.Create(t.Context(), resources.service, groups.CreateOpts{Name: "wire rule paths"}).Extract()
			require.NoError(t, err)
			created, err := rules.Create(t.Context(), resources.service, rules.CreateOpts{
				SecGroupID: group.ID, Direction: rules.DirIngress, EtherType: rules.EtherType4,
				Protocol: rules.ProtocolTCP, PortRangeMin: 22, PortRangeMax: 22,
				RemoteIPPrefix: "192.0.2.7/24", Description: "wire%2D-description",
			}).Extract()
			require.NoError(t, err)
			escaped := strings.Replace(created.ID, "-", "%2D", 1)
			canonical, encoded := securityGroupRulesPath+"/"+created.ID, securityGroupRulesPath+"/"+escaped
			auth := map[string]string{"X-Auth-Token": provider.Token()}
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
				{securityGroupRulesPath + "/" + strings.Replace(created.ID, "-", "%252D", 1), provider.Token(), http.StatusNotFound},
			} {
				status, _, body := request(t, instance, method, denied.path, "",
					map[string]string{"X-Auth-Token": denied.token})
				require.Equal(t, denied.status, status, "%s", body)
				if denied.status == http.StatusNotFound {
					assertPortNeutronError(t, body, "SecurityGroupRuleNotFound")
				}
			}
			status, _, body := request(t, instance, http.MethodPost, securityGroupRulesPath,
				fmt.Sprintf(`{"security_group_rule":{"security_group_id":%q,"direction":"ingress","ethertype":"IPv4"}}`,
					strings.Replace(group.ID, "-", "%2D", 1)), auth)
			require.Equal(t, http.StatusBadRequest, status, "%s", body)
			assertPortNeutronError(t, body, "HTTPBadRequest")
			expected := fmt.Sprintf(`{"security_group_rule":{
				"id":%q,"security_group_id":%q,"project_id":%q,"tenant_id":%q,
				"description":"wire%%2D-description","direction":"ingress","ethertype":"IPv4",
				"protocol":"tcp","port_range_min":22,"port_range_max":22,
				"remote_ip_prefix":"192.0.2.7/24","normalized_cidr":"192.0.2.0/24",
				"remote_group_id":null,"remote_address_group_id":null,"belongs_to_default_sg":false,
				"revision_number":0
			}}`, created.ID, group.ID, tokenProjectID(t, provider), tokenProjectID(t, provider))
			status, headers, baseline := request(t, instance, http.MethodGet, canonical, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", baseline)
			requireJSON(t, headers)
			assert.JSONEq(t, expected, withoutTimestamps(t, string(baseline)))

			status, headers, body = request(t, instance, method, encoded, "", auth)

			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			if method == http.MethodGet {
				require.Equal(t, http.StatusOK, status, "%s", body)
				requireJSON(t, headers)
				assert.JSONEq(t, expected, withoutTimestamps(t, string(body)))
				return
			}
			require.Equal(t, http.StatusNoContent, status, "%s", body)
			assert.Empty(t, body)
			status, _, body = request(t, instance, http.MethodGet, canonical, "", auth)
			require.Equal(t, http.StatusNotFound, status, "%s", body)
			assertPortNeutronError(t, body, "SecurityGroupRuleNotFound")
		})
	}
}
