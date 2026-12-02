package network_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

func TestDeviceIPSubstringUsesAllocatedFixedIPsAndRetainsUnboundDeviceIDs(t *testing.T) {
	f := newFloatingIPFixture(t, "203.0.113.0/24")
	projectID := f.seed.ProjectID
	_, err := f.service.BindPort(projectID, f.port.ID, "server", "compute:nova")
	require.NoError(t, err)
	second, err := f.service.CreatePort(projectID, f.seed.ID, "second", false, nil)
	require.NoError(t, err)
	_, err = f.service.BindPort(projectID, second.ID, "server", "compute:nova")
	require.NoError(t, err)
	empty := ""
	unaddressed, err := f.service.CreatePort(projectID, f.seed.ID, "unaddressed", false, &empty)
	require.NoError(t, err)
	_, err = f.service.BindPort(projectID, unaddressed.ID, "addressless", "compute:nova")
	require.NoError(t, err)
	_, err = f.service.CreatePort(projectID, f.seed.ID, "unbound", false, nil)
	require.NoError(t, err)
	foreignNetwork, err := f.service.Create("foreign", "private", false)
	require.NoError(t, err)
	_, err = f.service.CreateSubnet("foreign", foreignNetwork.ID, app.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.0.0.0/24"),
	})
	require.NoError(t, err)
	foreignPort, err := f.service.CreatePort("foreign", foreignNetwork.ID, "private", false, nil)
	require.NoError(t, err)
	_, err = f.service.BindPort("foreign", foreignPort.ID, "foreign-device", "compute:nova")
	require.NoError(t, err)

	for _, pattern := range []string{"10.0.0.", "10.0.0._", "10.0.0.%", "\x1c10.0.0.\x1f", " "} {
		assert.ElementsMatch(t, []string{"", f.router.ID, "server"}, f.service.DeviceIDsByFixedIPSubstring(projectID, pattern))
	}
	assert.Empty(t, f.service.DeviceIDsByFixedIPSubstring(projectID, "^10.0.0."))
	assert.Equal(t, []string{"foreign-device"}, f.service.DeviceIDsByFixedIPSubstring("foreign", "10.0.0."))
	floatingIP, err := f.service.CreateFloatingIP(projectID, app.FloatingIPCreate{
		NetworkID: f.external.ID, PortID: f.port.ID,
	})
	require.NoError(t, err)
	assert.NotContains(t, f.service.DeviceIDsByFixedIPSubstring(projectID, floatingIP.FloatingAddress.String()), "server")
}
