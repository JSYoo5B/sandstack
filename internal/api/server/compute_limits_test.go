package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/limits"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/limits.py#L41-L76
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/objects/instance.py#L1650-L1678
func TestGophercloudReadsProjectLimits(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary := newProjectClients(t, authenticate(t, instance))
	second := newProjectClients(t, authenticateSecond(t, instance))
	ctx := t.Context()
	imageID, _ := prepareSecondProjectBoot(t, second)
	before, err := limits.Get(ctx, second.compute, nil).Extract()
	require.NoError(t, err)
	require.Zero(t, before.Absolute.TotalInstancesUsed)

	created, err := servers.Create(ctx, second.compute, servers.CreateOpts{
		Name: "second-web", ImageRef: imageID, FlavorRef: "2",
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, second.compute, created.ID, "ACTIVE")
	after, err := limits.Get(ctx, second.compute, nil).Extract()
	require.NoError(t, err)
	primaryLimits, err := limits.Get(ctx, primary.compute, nil).Extract()
	require.NoError(t, err)

	assert.Equal(t, limits.Absolute{
		MaxTotalCores:         20,
		MaxImageMeta:          128,
		MaxServerMeta:         128,
		MaxPersonality:        5,
		MaxPersonalitySize:    10240,
		MaxTotalKeypairs:      100,
		MaxSecurityGroups:     -1,
		MaxSecurityGroupRules: -1,
		MaxServerGroups:       10,
		MaxServerGroupMembers: 10,
		MaxTotalFloatingIps:   -1,
		MaxTotalInstances:     10,
		MaxTotalRAMSize:       51200,
		TotalCoresUsed:        1,
		TotalInstancesUsed:    1,
		TotalRAMUsed:          2048,
	}, after.Absolute)
	assert.Equal(t, 1, primaryLimits.Absolute.TotalInstancesUsed)
	assert.Equal(t, 1, primaryLimits.Absolute.TotalCoresUsed)
	assert.Equal(t, 512, primaryLimits.Absolute.TotalRAMUsed)
}

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/policies/limits.py#L36-L65
func TestGophercloudLimitsForAnotherProjectNeedAdmin(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primaryProvider := authenticate(t, instance)
	primary := newProjectClients(t, primaryProvider)
	second := newProjectClients(t, authenticateSecond(t, instance))
	primaryProjectID := routerProjectID(t, primaryProvider)

	_, ownErr := limits.Get(t.Context(), primary.compute, limits.GetOpts{TenantID: primaryProjectID}).Extract()
	_, otherErr := limits.Get(t.Context(), second.compute, limits.GetOpts{TenantID: primaryProjectID}).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(ownErr, http.StatusForbidden), "%v", ownErr)
	assert.True(t, gophercloud.ResponseCodeIs(otherErr, http.StatusForbidden), "%v", otherErr)
}

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/views/limits.py#L22-L93
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/schemas/limits.py#L33-L78
func TestNovaLimitsWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	projectID := routerProjectID(t, provider)
	auth := map[string]string{"X-Auth-Token": provider.Token()}

	for _, path := range []string{computePath + "/limits", computePath + "/" + projectID + "/limits?extra=1"} {
		status, headers, body := request(t, instance, http.MethodGet, path, "", auth)

		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var response struct {
			Limits struct {
				Rate     []any          `json:"rate"`
				Absolute map[string]int `json:"absolute"`
			} `json:"limits"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		assert.NotNil(t, response.Limits.Rate)
		assert.Empty(t, response.Limits.Rate)
		assert.Equal(t, map[string]int{
			"maxImageMeta":            128,
			"maxPersonality":          5,
			"maxPersonalitySize":      10240,
			"maxSecurityGroupRules":   -1,
			"maxSecurityGroups":       -1,
			"maxServerGroupMembers":   10,
			"maxServerGroups":         10,
			"maxServerMeta":           128,
			"maxTotalCores":           20,
			"maxTotalFloatingIps":     -1,
			"maxTotalInstances":       10,
			"maxTotalKeypairs":        100,
			"maxTotalRAMSize":         51200,
			"totalCoresUsed":          1,
			"totalFloatingIpsUsed":    0,
			"totalInstancesUsed":      1,
			"totalRAMUsed":            512,
			"totalSecurityGroupsUsed": 0,
			"totalServerGroupsUsed":   0,
		}, response.Limits.Absolute)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/limits.py#L80-L84
func TestNovaLimitsReadLastTenantWire(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")

	status, _, body := computeVersionCall(t, instance, admin, "2.1", http.MethodGet,
		"/limits?tenant_id=absent&tenant_id="+projectID, "")

	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"totalInstancesUsed":1`)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L487-L488
func TestNovaAttachmentDeleteIgnoresBodyWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)

	status, headers, body := computeVersionCall(t, instance, member, "2.1", http.MethodDelete,
		"/servers/"+fixtureServerID+"/os-volume_attachments/absent", "{}")

	requireNovaMessage(t, http.StatusNotFound, "itemNotFound", "Volume absent could not be found.",
		status, headers, body)
}
