package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L208-L224
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L261-L344
func TestGophercloudManagesSecurityGroupWithEscapedID(t *testing.T) {
	instance := startServer(t, "")
	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	client, ctx := resources.service, t.Context()
	created, err := groups.Create(ctx, client, groups.CreateOpts{
		Name: "initial", Description: "preserved",
	}).Extract()
	require.NoError(t, err)
	require.Len(t, created.Rules, 2)
	for _, rule := range created.Rules {
		read, err := rules.Get(ctx, client, rule.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, rule.ID, read.ID)
		assert.Equal(t, created.ID, read.SecGroupID)
	}
	escaped := strings.Replace(created.ID, "-", "%2D", 1)

	baseline, err := groups.Get(ctx, client, escaped).Extract()
	require.NoError(t, err)
	assert.Equal(t, created, baseline)
	description := "literal%2D-description"
	updated, err := groups.Update(ctx, client, escaped, groups.UpdateOpts{
		Name: "literal%31-name", Description: &description,
	}).Extract()
	require.NoError(t, err)
	want := *created
	want.Name, want.Description = "literal%31-name", description
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	canonical, err := groups.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, updated, canonical)
	list := func() []groups.SecGroup {
		t.Helper()
		pages, err := groups.List(client, groups.ListOpts{ID: created.ID}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := groups.ExtractGroups(pages)
		require.NoError(t, err)
		return listed
	}
	assert.Equal(t, withoutRevisionState([]groups.SecGroup{want}), withoutRevisionState(list()))
	bound := []string{created.ID}
	port, err := ports.Create(ctx, client, ports.CreateOpts{
		NetworkID: resources.networkID, SecurityGroups: &bound,
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, bound, port.SecurityGroups)

	err = groups.Delete(ctx, client, escaped).ExtractErr()

	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	retained, err := groups.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, updated, retained)
	retainedPort, err := ports.Get(ctx, client, port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, port, retainedPort)
	require.NoError(t, ports.Delete(ctx, client, port.ID).ExtractErr())

	require.NoError(t, groups.Delete(ctx, client, escaped).ExtractErr())

	_, err = groups.Get(ctx, client, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	assert.Empty(t, list())
	for _, rule := range created.Rules {
		_, err := rules.Get(ctx, client, rule.ID).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L208-L224
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L261-L377
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L215-L236
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/standardattrdescription.py#L22-L27
func TestNeutronSecurityGroupRoutesDecodeIDOnce(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			provider, second := authenticate(t, instance), authenticateSecond(t, instance)
			resources := createRouterInterfaceResources(t, provider)
			created, err := groups.Create(t.Context(), resources.service, groups.CreateOpts{
				Name: "initial", Description: "preserved",
			}).Extract()
			require.NoError(t, err)
			escaped := strings.Replace(created.ID, "-", "%2D", 1)
			canonical, encoded := securityGroupsPath+"/"+created.ID, securityGroupsPath+"/"+escaped
			auth := map[string]string{"X-Auth-Token": provider.Token()}
			payload := ""
			if method == http.MethodPut {
				payload = `{"security_group":{"name":"wire%31-name","description":"wire%2D-description"}}`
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
				{securityGroupsPath + "/" + strings.Replace(created.ID, "-", "%252D", 1), provider.Token(), http.StatusNotFound},
			} {
				status, _, body := request(t, instance, method, denied.path, payload,
					map[string]string{"X-Auth-Token": denied.token})
				require.Equal(t, denied.status, status, "%s", body)
				if denied.status == http.StatusNotFound {
					assertPortNeutronError(t, body, "SecurityGroupNotFound")
				}
			}
			if method == http.MethodPut {
				for _, invalid := range []string{
					`{"security_group":{"project_id":"literal%31-project"}}`,
					`{"security_group":{"security_group_rules":[]}}`,
				} {
					status, _, body := request(t, instance, method, encoded, invalid, auth)
					require.Equal(t, http.StatusBadRequest, status, "%s", body)
					assertPortNeutronError(t, body, "HTTPBadRequest")
				}
			}
			status, _, baseline := request(t, instance, http.MethodGet, canonical, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", baseline)
			var expected struct {
				Group groups.SecGroup `json:"security_group"`
			}
			require.NoError(t, json.Unmarshal(baseline, &expected))
			assert.Equal(t, *created, expected.Group)

			status, headers, body := request(t, instance, method, encoded, payload, auth)

			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			if method == http.MethodDelete {
				require.Equal(t, http.StatusNoContent, status, "%s", body)
				assert.Empty(t, body)
				status, _, body = request(t, instance, http.MethodGet, canonical, "", auth)
				require.Equal(t, http.StatusNotFound, status, "%s", body)
				assertPortNeutronError(t, body, "SecurityGroupNotFound")
				return
			}
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			if method == http.MethodGet {
				assert.JSONEq(t, string(baseline), string(body))
				return
			}
			expected.Group.Name, expected.Group.Description = "wire%31-name", "wire%2D-description"
			var updated struct {
				Group groups.SecGroup `json:"security_group"`
			}
			require.NoError(t, json.Unmarshal(body, &updated))
			assert.Equal(t, withoutRevisionState(expected), withoutRevisionState(updated))
			status, _, canonicalBody := request(t, instance, http.MethodGet, canonical, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", canonicalBody)
			assert.JSONEq(t, string(body), string(canonicalBody))
		})
	}
}
