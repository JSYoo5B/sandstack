package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Explicit MAC submission requires the MAC policy even when its value is unchanged.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/port.py
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/policy.py
func TestPortMACUpdatePolicyDiagnosticsWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	baseline := f.allocatedPort(t)
	port := decodePortMACWire(t, baseline)
	for _, test := range []struct {
		name, mac, fields, rule string
	}{
		{"same value", port.MAC, "", "(rule:update_port and rule:update_port:mac_address)"},
		{"changed value", "02:aa:bb:cc:dd:02", "", "(rule:update_port and rule:update_port:mac_address)"},
		{"explicit fixed IPs", port.MAC, `,"fixed_ips":[]`,
			"((rule:update_port and rule:update_port:mac_address) and rule:update_port:fixed_ips)"},
		{"fixed IP subattributes preserve submitted order", port.MAC,
			fmt.Sprintf(`,"fixed_ips":[{"ip_address":"10.66.0.21","subnet_id":%q}]`, f.subnetID),
			"((rule:update_port and rule:update_port:mac_address) and (rule:update_port:fixed_ips and " +
				"(rule:update_port:fixed_ips:ip_address and rule:update_port:fixed_ips:subnet_id)))"},
		{"address pairs and port security", port.MAC, `,"allowed_address_pairs":[],"port_security_enabled":true`,
			"(((rule:update_port and rule:update_port:mac_address) and rule:update_port:allowed_address_pairs) " +
				"and rule:update_port:port_security_enabled)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := f.send(t, http.MethodPut, portsPath+"/"+port.ID,
				fmt.Sprintf(`{"port":{"mac_address":%q%s}}`, test.mac, test.fields), f.owner, http.StatusForbidden)

			assert.Equal(t, wireNeutronError{Type: "PolicyNotAuthorized", Message: test.rule + " is disallowed by policy"},
				decodeNeutronError(t, body))
			assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, portsPath+"/"+port.ID,
				"", f.owner, http.StatusOK)))
		})
	}
}

func TestPortMACUpdateSharedNetworkManagerDeniedWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	manager := newPortMACManagerClient(t, f.instance, f.targetProject)
	auth := map[string]string{"X-Auth-Token": manager.TokenID}
	f.send(t, http.MethodPost, rbacPoliciesPath, fmt.Sprintf(
		`{"rbac_policy":{"object_type":"network","object_id":%q,"target_tenant":%q,"action":"access_as_shared"}}`,
		f.networkID, f.targetProject), f.owner, http.StatusCreated)
	baseline := f.send(t, http.MethodPost, portsPath, f.payload("", ""), auth, http.StatusCreated)
	port := decodePortMACWire(t, baseline)

	body := f.send(t, http.MethodPut, portsPath+"/"+port.ID,
		fmt.Sprintf(`{"port":{"mac_address":%q}}`, port.MAC), auth, http.StatusForbidden)

	assert.Equal(t, wireNeutronError{Type: "PolicyNotAuthorized",
		Message: "(rule:update_port and rule:update_port:mac_address) is disallowed by policy"}, decodeNeutronError(t, body))
	assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, portsPath+"/"+port.ID, "", auth, http.StatusOK)))
}

// The source accidentally supplies Python's built-in id as the diagnostic port ID.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/db/db_base_plugin_v2.py#L1541-L1547
// https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/exceptions/__init__.py#L610-L613
func TestPortMACUpdateNetworkDeviceOwnerWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	manager := newPortMACManagerClient(t, f.instance, f.ownerProject)
	auth := map[string]string{"X-Auth-Token": manager.TokenID}
	router, err := routers.Create(t.Context(), manager, routers.CreateOpts{Name: "mac-update-router"}).Extract()
	require.NoError(t, err)
	added, err := routers.AddInterface(t.Context(), manager, router.ID, routers.AddInterfaceOpts{SubnetID: f.subnetID}).Extract()
	require.NoError(t, err)
	baseline := f.send(t, http.MethodGet, portsPath+"/"+added.PortID, "", auth, http.StatusOK)
	port := decodePortMACWire(t, baseline)

	same := f.send(t, http.MethodPut, portsPath+"/"+port.ID,
		fmt.Sprintf(`{"port":{"mac_address":%q}}`, port.MAC), auth, http.StatusOK)
	assert.JSONEq(t, string(baseline), string(same))
	body := f.send(t, http.MethodPut, portsPath+"/"+port.ID,
		`{"port":{"mac_address":"02:aa:bb:cc:dd:02","name":"must-not-persist"}}`, auth, http.StatusConflict)

	assert.Equal(t, wireNeutronError{Type: "UnsupportedPortDeviceOwner", Message: "Operation mac address update is not supported for device_owner network:router_interface on port <built-in function id>."},
		decodeNeutronError(t, body))
	assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, portsPath+"/"+port.ID, "", auth, http.StatusOK)))
}

// IPAM validation runs before the MAC uniqueness check, inside the same writer.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/db/db_base_plugin_v2.py#L1640-L1675
func TestPortMACUpdateIPAMBeforeDuplicateIsAtomicWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	manager := newPortMACManagerClient(t, f.instance, f.ownerProject)
	auth := map[string]string{"X-Auth-Token": manager.TokenID}
	baseline := f.allocatedPort(t)
	port := decodePortMACWire(t, baseline)
	other := decodePortMACWire(t, f.send(t, http.MethodPost, portsPath,
		f.payload(`"02:aa:bb:cc:dd:02"`, ""), f.owner, http.StatusCreated))
	listed := f.list(t, auth)
	for _, test := range []struct {
		name, address string
		status        int
		want          wireNeutronError
	}{
		{"invalid IP before duplicate MAC", "10.66.0.255", http.StatusBadRequest,
			wireNeutronError{Type: "InvalidIpForSubnet", Message: "IP address 10.66.0.255 is not a valid IP for the specified subnet."}},
		{"valid new IP with duplicate MAC rolls back", "10.66.0.90", http.StatusConflict,
			wireNeutronError{Type: "MacAddressInUse", Message: fmt.Sprintf(
				"Unable to complete operation for network %s. The mac address %s is in use.", f.networkID, other.MAC)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := f.send(t, http.MethodPut, portsPath+"/"+port.ID, fmt.Sprintf(
				`{"port":{"mac_address":%q,"name":"must-not-persist","fixed_ips":[{"subnet_id":%q,"ip_address":%q}]}}`,
				other.MAC, f.subnetID, test.address), auth, test.status)

			assert.Equal(t, test.want, decodeNeutronError(t, body))
			assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, portsPath+"/"+port.ID, "", auth, http.StatusOK)))
			assert.JSONEq(t, string(listed), string(f.list(t, auth)))
		})
	}
	allocated := decodePortMACWire(t, f.send(t, http.MethodPost, portsPath, f.payload("", fmt.Sprintf(
		`,"fixed_ips":[{"subnet_id":%q,"ip_address":"10.66.0.90"}]`, f.subnetID)), f.owner, http.StatusCreated))
	assert.JSONEq(t, fmt.Sprintf(`[{"subnet_id":%q,"ip_address":"10.66.0.90"}]`, f.subnetID),
		string(allocated.FixedIPs), "the rejected update must not consume the candidate address")
}
