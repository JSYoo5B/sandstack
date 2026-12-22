package network_test

import (
	"testing"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/qos_plugin.py#L714-L731
func TestMinimumBandwidthRuleRefusedForServerPorts(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	policy, err := service.CreateQoSPolicy("owner", app.QoSPolicyCreate{})
	require.NoError(t, err)
	port, err := service.CreatePortWithRequest("owner", fixtureID(1000), app.PortCreate{
		QoS: &app.QoSAttachment{PolicyID: policy.ID, ProjectID: "owner"},
	})
	require.NoError(t, err)
	_, err = service.BindPort("owner", port.ID, "server", domain.DeviceOwnerCompute)
	require.NoError(t, err)
	rate := 1

	_, minimum := service.CreateQoSRule(
		"owner", policy.ID, domain.QoSRuleMinimumBandwidth, app.QoSRuleUpdate{MinKBps: &rate})
	_, limit := service.CreateQoSRule(
		"owner", policy.ID, domain.QoSRuleBandwidthLimit, app.QoSRuleUpdate{MaxKBps: &rate})

	assert.ErrorIs(t, minimum, app.ErrQoSPlacementUpdate)
	assert.NoError(t, limit)
}
