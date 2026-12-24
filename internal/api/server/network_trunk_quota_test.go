package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/trunks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/quotas/requests.go
func TestGophercloudRecoversFromTrunkQuotaExhaustion(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	project := tokenProjectID(t, provider)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	admin := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	ids := createTrunkPorts(t, client, 2)
	defaults, err := quotas.Get(ctx, client, project).Extract()
	require.NoError(t, err)
	limited, err := quotas.Update(ctx, admin, project, quotas.UpdateOpts{
		Trunk: gophercloud.IntToPointer(1),
	}).Extract()
	require.NoError(t, err)

	first, err := trunks.Create(ctx, client, trunks.CreateOpts{PortID: ids[0]}).Extract()
	require.NoError(t, err)
	_, overQuota := trunks.Create(ctx, client, trunks.CreateOpts{PortID: ids[1]}).Extract()
	detail, err := quotas.GetDetail(ctx, client, project).Extract()
	require.NoError(t, err)
	require.NoError(t, trunks.Delete(ctx, client, first.ID).ExtractErr())
	retried, err := trunks.Create(ctx, client, trunks.CreateOpts{PortID: ids[1]}).Extract()
	require.NoError(t, err)

	assert.Equal(t, -1, defaults.Trunk)
	assert.Equal(t, 1, limited.Trunk)
	assert.True(t, gophercloud.ResponseCodeIs(overQuota, http.StatusConflict), "%v", overQuota)
	assert.Equal(t, quotas.QuotaDetail{Limit: 1, Used: 1}, detail.Trunk)
	assert.Equal(t, ids[1], retried.PortID)
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/trunk.py#L26-L36
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L473-L512
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/quota/driver_nolock.py#L61-L83
func TestNeutronTrunkQuotaWire(t *testing.T) {
	const missing = "00000000-0000-4000-8000-000000000000"
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	token, project := provider.Token(), tokenProjectID(t, provider)
	admin := issueAdminToken(t, instance, "").ID
	reader := imagePolicyToken(t, instance, project, "reader")
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	ids := createTrunkPorts(t, client, 3)
	quota := func(body string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPut, quotasPath+"/"+project, `{"quota":`+body+`}`, admin)
	}
	create := func(body, token string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPost, trunkPath, body, token)
	}
	item := func(port string) string { return `{"port_id":"` + port + `"}` }
	overQuota := neutronError("OverQuota", "Quota exceeded for resources: ['trunk'].")
	createPolicyNetworkResource(t, instance, trunkPath, `{"trunk":`+item(ids[0])+`}`, token)

	belowStatus, below := quota(`{"trunk":0}`)
	limitStatus, limited := quota(`{"trunk":2}`)
	require.Equal(t, http.StatusOK, limitStatus, "%s", limited)
	invalidStatus, _ := create(`{"trunk":{}}`, token)
	createPolicyNetworkResource(t, instance, trunkPath, `{"trunk":`+item(ids[1])+`}`, token)
	missingStatus, missingPort := create(`{"trunk":`+item(missing)+`}`, token)
	readerStatus, readerBody := create(`{"trunk":`+item(ids[2])+`}`, reader)
	foreignStatus, foreign := create(`{"trunk":{"port_id":"`+ids[2]+`","project_id":"`+project+`"}}`, admin)
	adminStatus, adminBody := create(`{"trunk":`+item(ids[2])+`}`, admin)
	_, details := networkPolicySend(t, instance, http.MethodGet, quotasPath+"/"+project+"/details.json", "", token)
	_, defaults := networkPolicySend(t, instance, http.MethodGet, quotasPath+"/"+project+"/default", "", token)

	assert.Equal(t, http.StatusBadRequest, belowStatus)
	assert.JSONEq(t, neutronError("HTTPBadRequest",
		"Quota limit 0 for trunk must be greater than or equal to already used 1"), string(below))
	assert.Contains(t, string(limited), `"trunk":2`)
	assert.Equal(t, http.StatusBadRequest, invalidStatus)
	for name, refusal := range map[string]struct {
		status int
		body   []byte
	}{
		"missing port": {missingStatus, missingPort}, "administrator for the project": {foreignStatus, foreign},
	} {
		assert.Equal(t, http.StatusConflict, refusal.status, name)
		assert.JSONEq(t, overQuota, string(refusal.body), name)
	}
	assert.Equal(t, http.StatusForbidden, readerStatus)
	assert.JSONEq(t, neutronPolicyRefusal("rule:create_trunk"), string(readerBody))
	assert.Equal(t, http.StatusCreated, adminStatus, "%s", adminBody)
	assert.Contains(t, string(details), `"trunk":{"limit":2,"used":2,"reserved":0}`)
	assert.Contains(t, string(defaults), `"trunk":-1`)
}
