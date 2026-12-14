package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/quotasv2.py#L51-L90
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/quotasv2.py#L121-L131
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/quotasv2_detail.py#L47-L62
func TestGophercloudReadsQuotaWithEscapedProjectID(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	client, ctx := resources.service, t.Context()
	projectID := tokenProjectID(t, provider)
	escaped := fmt.Sprintf("%%%02X%s", projectID[0], projectID[1:])
	limits, err := quotas.Get(ctx, client, projectID).Extract()
	require.NoError(t, err)
	before, err := quotas.GetDetail(ctx, client, projectID).Extract()
	require.NoError(t, err)

	encodedLimits, err := quotas.Get(ctx, client, escaped).Extract()

	require.NoError(t, err)
	assert.Equal(t, limits, encodedLimits)
	var defaults struct {
		Quota quotas.Quota `json:"quota"`
	}
	_, err = client.Get(ctx, client.ServiceURL("quotas", escaped, "default"), &defaults,
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)
	assert.Equal(t, *limits, defaults.Quota)
	encodedDetail, err := quotas.GetDetail(ctx, client, escaped).Extract()
	require.NoError(t, err)
	assert.Equal(t, before, encodedDetail)
	network, err := networks.Create(ctx, client, networks.CreateOpts{Name: "encoded quota usage"}).Extract()
	require.NoError(t, err)

	after, err := quotas.GetDetail(ctx, client, escaped).Extract()

	require.NoError(t, err)
	want := *before
	want.Network.Used++
	assert.Equal(t, &want, after)
	canonicalDetail, err := quotas.GetDetail(ctx, client, projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, after, canonicalDetail)
	currentLimits, err := quotas.Get(ctx, client, escaped).Extract()
	require.NoError(t, err)
	assert.Equal(t, limits, currentLimits)
	require.NoError(t, networks.Delete(ctx, client, network.ID).ExtractErr())
	cleared, err := quotas.GetDetail(ctx, client, escaped).Extract()
	require.NoError(t, err)
	assert.Equal(t, before, cleared)
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/quotasv2.py#L51-L90
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/quotasv2_detail.py#L47-L62
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/conf/policies/quotas.py#L27-L83
func TestNeutronQuotaRoutesDecodeProjectIDOnce(t *testing.T) {
	for _, suffix := range []string{"", "/default", "/details", "/details.json"} {
		t.Run("quota"+suffix, func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			provider, second := authenticate(t, instance), authenticateSecond(t, instance)
			projectID := tokenProjectID(t, provider)
			escaped := fmt.Sprintf("%%%02X%s", projectID[0], projectID[1:])
			canonical := quotasPath + "/" + projectID
			encoded := quotasPath + "/" + escaped
			auth := map[string]string{"X-Auth-Token": provider.Token()}
			unscoped := unscopedNetworkClient(t, instance.URL)
			for _, rejected := range []struct {
				path, token string
				status      int
			}{
				{encoded + suffix, "", http.StatusUnauthorized},
				{encoded + suffix, "invalid-token", http.StatusUnauthorized},
				{encoded + suffix, unscoped.ProviderClient.Token(), http.StatusForbidden},
				{encoded + suffix + "?fields=network", provider.Token(), http.StatusBadRequest},
			} {
				status, _, body := request(t, instance, http.MethodGet, rejected.path, "",
					map[string]string{"X-Auth-Token": rejected.token})
				require.Equal(t, rejected.status, status, "%s", body)
			}
			for _, denied := range []struct{ path, token string }{
				{canonical + suffix, second.Token()},
				{encoded + suffix, second.Token()},
				{quotasPath + "/%25" + escaped[1:] + suffix, provider.Token()},
			} {
				status, headers, body := request(t, instance, http.MethodGet, denied.path, "",
					map[string]string{"X-Auth-Token": denied.token})
				require.Equal(t, http.StatusForbidden, status, "%s", body)
				requireJSON(t, headers)
				if suffix == "/details" || suffix == "/details.json" {
					assert.JSONEq(t, `{"NeutronError":{"type":"AdminRequired","message":"User does not have admin privileges: Only admin is authorized to access quotas for another project.","detail":""}}`, string(body))
				} else {
					assert.JSONEq(t, `{"NeutronError":{"type":"PolicyNotAuthorized","message":"rule:get_quota is disallowed by policy","detail":""}}`, string(body))
				}
			}
			status, headers, baseline := request(t, instance, http.MethodGet, canonical+suffix, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", baseline)
			requireJSON(t, headers)
			var wrapper map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(baseline, &wrapper))
			require.Contains(t, wrapper, "quota")
			assert.Len(t, wrapper, 1)

			status, headers, body := request(t, instance, http.MethodGet, encoded+suffix, "", auth)

			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			assert.JSONEq(t, string(baseline), string(body))
			for _, write := range []struct{ method, body, rule string }{
				{http.MethodPut, `{"quota":{"network":1}}`, "update_quota"},
				{http.MethodDelete, "", "delete_quota"},
			} {
				status, _, body := request(t, instance, write.method, encoded, write.body, auth)
				require.Equal(t, http.StatusForbidden, status, "%s", body)
				assert.JSONEq(t, fmt.Sprintf(`{"NeutronError":{"type":"PolicyNotAuthorized","message":%q,"detail":""}}`,
					"rule:"+write.rule+" is disallowed by policy"), string(body))
			}
			status, _, body = request(t, instance, http.MethodGet, canonical+suffix, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.JSONEq(t, string(baseline), string(body))
		})
	}
}
