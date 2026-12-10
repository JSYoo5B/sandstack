package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const portMACWireMissingID = "5e922da8-76b3-40cb-a252-a1eef1edac56"

// https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/api/converters.py#L356-L372
// https://github.com/netaddr/netaddr/blob/85a7b25304732785ddee31be3a644a77a243a978/netaddr/eui/__init__.py#L330-L427
func TestPortMACCreateConversionWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	for _, test := range []struct {
		name, input, canonical string
	}{
		{"omitted", "", ""},
		{"explicit null regenerates", "null", ""},
		{"integer", "1", "00:00:00:00:00:01"},
		{"boolean true", "true", "00:00:00:00:00:01"},
		{"Unicode decimal string", `"１"`, "00:00:00:00:00:01"},
		{"small EUI64", `"00:00:00:00:00:00:00:01"`, "00:00:00:00:00:01"},
		{"alternate format", `"FA-16-3E-00-00-AA"`, "fa:16:3e:00:00:aa"},
		{"multicast is accepted", `"01:00:5e:00:00:01"`, "01:00:5e:00:00:01"},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := f.send(t, http.MethodPost, portsPath, f.payload(test.input, ""), f.owner, http.StatusCreated)
			port := decodePortMACWire(t, body)
			if test.canonical == "" {
				assertLocalUnicastMAC(t, port.MAC)
			} else {
				assert.Equal(t, test.canonical, port.MAC)
			}
			assert.JSONEq(t, string(body), string(f.send(t, http.MethodGet, portsPath+"/"+port.ID,
				"", f.owner, http.StatusOK)))
			f.send(t, http.MethodDelete, portsPath+"/"+port.ID, "", f.owner, http.StatusNoContent)
		})
	}
}

// These selected cases cross the sanitizer, validator and unhandled conversion boundaries.
// https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/api/validators/__init__.py#L646-L671
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/api/api_common.py#L514-L521
func TestPortMACCreateValidationPreservesAllocatedPortWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	baseline := f.allocatedPort(t)
	port := decodePortMACWire(t, baseline)
	listed := f.list(t, f.owner)
	for _, test := range []struct {
		name, input, invalid string
		status               int
	}{
		{"false canonicalizes to zero", "false", "00:00:00:00:00:00", http.StatusBadRequest},
		{"integer zero", "0", "00:00:00:00:00:00", http.StatusBadRequest},
		{"broadcast", `"FF:FF:FF:FF:FF:FF"`, "ff:ff:ff:ff:ff:ff", http.StatusBadRequest},
		{"malformed string", `"not-a-mac"`, "not-a-mac", http.StatusBadRequest},
		{"float", "1.0", "", http.StatusInternalServerError},
		{"list", "[]", "", http.StatusInternalServerError},
		{"object", "{}", "", http.StatusInternalServerError},
		{"EUI64 wider than EUI48", "281474976710656", "", http.StatusInternalServerError},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := f.send(t, http.MethodPost, portsPath, f.payload(test.input, ""), f.owner, test.status)
			want := wireNeutronError{Type: "HTTPBadRequest", Message: fmt.Sprintf(
				"Invalid input for mac_address. Reason: '%s' is not a valid MAC address.", test.invalid)}
			if test.status == http.StatusInternalServerError {
				want = wireNeutronError{Type: "HTTPInternalServerError",
					Message: "Request Failed: internal server error while processing your request."}
			}
			assert.Equal(t, want, decodeNeutronError(t, body))
			assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, portsPath+"/"+port.ID,
				"", f.owner, http.StatusOK)))
			assert.JSONEq(t, string(listed), string(f.list(t, f.owner)))
		})
	}
}

// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/db/db_base_plugin_v2.py#L1549-L1559
// https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/exceptions/__init__.py#L295-L306
func TestPortMACCreateDuplicatePrecedesAllocationAndQuotaPrecedesDuplicateWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	baseline := f.allocatedPort(t)
	port := decodePortMACWire(t, baseline)
	f.send(t, http.MethodPut, subnetsPath+"/"+f.subnetID,
		`{"subnet":{"allocation_pools":[{"start":"10.66.0.20","end":"10.66.0.20"}]}}`, f.owner, http.StatusOK)
	listed := f.list(t, f.owner)
	fields := fmt.Sprintf(`,"security_groups":[%q],"extra_dhcp_opts":[`+
		`{"opt_name":"bootfile-name","opt_value":"first","ip_version":4},`+
		`{"opt_name":"bootfile-name","opt_value":"second","ip_version":"4"}]`, portMACWireMissingID)
	body := f.send(t, http.MethodPost, portsPath, f.payload(`"02:AA:BB:CC:DD:01"`, fields),
		f.owner, http.StatusConflict)
	assert.Equal(t, wireNeutronError{Type: "MacAddressInUse", Message: fmt.Sprintf(
		"Unable to complete operation for network %s. The mac address %s is in use.", f.networkID, port.MAC)},
		decodeNeutronError(t, body))
	assert.JSONEq(t, string(listed), string(f.list(t, f.owner)))
	for _, mac := range []string{`"02:aa:bb:cc:dd:02"`, ""} {
		exhausted := f.send(t, http.MethodPost, portsPath, f.payload(mac, fields), f.owner, http.StatusConflict)
		assert.Equal(t, wireNeutronError{Type: "IpAddressGenerationFailure",
			Message: "No more IP addresses available on network " + f.networkID + "."}, decodeNeutronError(t, exhausted))
		assert.JSONEq(t, string(listed), string(f.list(t, f.owner)))
	}
	f.send(t, http.MethodPut, "/_sandstack/network/projects/"+f.ownerProject+"/port-quota", `{"limit":1}`,
		map[string]string{"X-SandStack-Admin-Token": adminToken}, http.StatusNoContent)
	over := f.send(t, http.MethodPost, portsPath, f.payload(`"02:AA:BB:CC:DD:01"`, ""),
		f.owner, http.StatusConflict)
	assert.Equal(t, wireNeutronError{Type: "OverQuota", Message: "Quota exceeded for resources: ['port']."},
		decodeNeutronError(t, over))
	assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, portsPath+"/"+port.ID,
		"", f.owner, http.StatusOK)))
	f.send(t, http.MethodDelete, portsPath+"/"+port.ID, "", f.owner, http.StatusNoContent)
	reused := decodePortMACWire(t, f.send(t, http.MethodPost, portsPath,
		f.payload(`"02:AA:BB:CC:DD:01"`, ""), f.owner, http.StatusCreated))
	assert.Equal(t, port.MAC, reused.MAC)
	assert.JSONEq(t, string(port.FixedIPs), string(reused.FixedIPs), "failures consumed no address lease")
}

// The policy string comes from Neutron's attribute/subattribute composition.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/policy.py
func TestPortMACCreateSharedNetworkPolicyWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	hidden := f.send(t, http.MethodPost, portsPath, f.payload("null", ""), f.target, http.StatusNotFound)
	assert.Equal(t, wireNeutronError{Type: "NetworkNotFound", Message: "Network " + f.networkID + " could not be found."},
		decodeNeutronError(t, hidden))
	f.send(t, http.MethodPost, rbacPoliciesPath, fmt.Sprintf(
		`{"rbac_policy":{"object_type":"network","object_id":%q,"target_tenant":%q,"action":"access_as_shared"}}`,
		f.networkID, f.targetProject), f.owner, http.StatusCreated)
	generated := f.send(t, http.MethodPost, portsPath, f.payload("", ""), f.target, http.StatusCreated)
	port := decodePortMACWire(t, generated)
	assertLocalUnicastMAC(t, port.MAC)
	listed := f.list(t, f.target)
	for _, test := range []struct {
		input, fields, rule string
	}{
		{"null", "", "(rule:create_port and rule:create_port:mac_address)"},
		{"1", `,"fixed_ips":[]`,
			"((rule:create_port and rule:create_port:mac_address) and rule:create_port:fixed_ips)"},
		{`"02:aa:bb:cc:dd:02"`, fmt.Sprintf(`,"fixed_ips":[{"ip_address":"10.66.0.90","subnet_id":%q}]`, f.subnetID),
			"((rule:create_port and rule:create_port:mac_address) and (rule:create_port:fixed_ips and " +
				"(rule:create_port:fixed_ips:ip_address and rule:create_port:fixed_ips:subnet_id)))"},
	} {
		body := f.send(t, http.MethodPost, portsPath, f.payload(test.input, test.fields), f.target, http.StatusForbidden)
		assert.Equal(t, wireNeutronError{Type: "PolicyNotAuthorized", Message: test.rule + " is disallowed by policy"},
			decodeNeutronError(t, body))
		assert.JSONEq(t, string(listed), string(f.list(t, f.target)))
	}
	f.send(t, http.MethodPut, "/_sandstack/network/projects/"+f.targetProject+"/port-quota", `{"limit":1}`,
		map[string]string{"X-SandStack-Admin-Token": adminToken}, http.StatusNoContent)
	over := f.send(t, http.MethodPost, portsPath, f.payload("null", ""), f.target, http.StatusConflict)
	assert.Equal(t, wireNeutronError{Type: "OverQuota", Message: "Quota exceeded for resources: ['port']."},
		decodeNeutronError(t, over))
	assert.JSONEq(t, string(generated), string(f.send(t, http.MethodGet, portsPath+"/"+port.ID,
		"", f.target, http.StatusOK)))
}

func TestPortMACCreateMissingNetworkPrecedesImplicitDefaultWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	quota := func() json.RawMessage {
		body := f.send(t, http.MethodGet, quotasPath+"/"+f.targetProject+"/details", "", f.target, http.StatusOK)
		var result struct {
			Quota map[string]json.RawMessage `json:"quota"`
		}
		require.NoError(t, json.Unmarshal(body, &result))
		return result.Quota["security_group"]
	}
	before := quota()
	body := f.send(t, http.MethodPost, portsPath,
		fmt.Sprintf(`{"port":{"network_id":%q,"mac_address":null}}`, portMACWireMissingID),
		f.target, http.StatusNotFound)
	assert.Equal(t, wireNeutronError{Type: "NetworkNotFound", Message: "Network " + portMACWireMissingID + " could not be found."},
		decodeNeutronError(t, body))
	assert.JSONEq(t, string(before), string(quota()), "a missing network must not create a default group")
}

// https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/exceptions/allowedaddresspairs.py#L28-L30
func TestPortMACCreateResolvedPairsPrecedeDHCPStorageWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	baseline := f.allocatedPort(t)
	listed := f.list(t, f.owner)
	const chosenMAC = "02:aa:bb:cc:dd:03"
	const pairIP = "192.0.2.50"
	allocation := fmt.Sprintf(`,"fixed_ips":[{"subnet_id":%q,"ip_address":"10.66.0.21"}]`, f.subnetID)
	for _, test := range []struct {
		pairs, diagnosticMAC string
	}{
		{fmt.Sprintf(`[{"ip_address":%q},{"ip_address":%q,"mac_address":%q}]`, pairIP, pairIP, chosenMAC), chosenMAC},
		{fmt.Sprintf(`[{"ip_address":%q,"mac_address":%q},{"ip_address":%q,"mac_address":%q}]`, pairIP, chosenMAC, pairIP, chosenMAC), chosenMAC},
		{fmt.Sprintf(`[{"ip_address":%q},{"ip_address":%q}]`, pairIP, pairIP), "None"},
	} {
		fields := allocation + `,"allowed_address_pairs":` + test.pairs + `,"extra_dhcp_opts":[` +
			`{"opt_name":"bootfile-name","opt_value":"first"},{"opt_name":"bootfile-name","opt_value":"second"}]`
		body := f.send(t, http.MethodPost, portsPath, f.payload(`"`+chosenMAC+`"`, fields), f.owner, http.StatusBadRequest)
		assert.Equal(t, wireNeutronError{Type: "DuplicateAddressPairInRequest", Message: fmt.Sprintf(
			"Request contains duplicate address pair: mac_address %s ip_address %s.", test.diagnosticMAC, pairIP)},
			decodeNeutronError(t, body))
		assert.JSONEq(t, string(listed), string(f.list(t, f.owner)))
	}
	original := decodePortMACWire(t, baseline)
	assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, portsPath+"/"+original.ID, "", f.owner, http.StatusOK)))
	reused := decodePortMACWire(t, f.send(t, http.MethodPost, portsPath,
		f.payload(`"`+chosenMAC+`"`, allocation), f.owner, http.StatusCreated))
	assert.Equal(t, chosenMAC, reused.MAC)
	assert.JSONEq(t, fmt.Sprintf(`[{"subnet_id":%q,"ip_address":"10.66.0.21"}]`, f.subnetID), string(reused.FixedIPs))
}

type portMACWireFixture struct {
	instance                    *httptest.Server
	owner, target               map[string]string
	ownerProject, targetProject string
	networkID, subnetID         string
}

func newPortMACWireFixture(t *testing.T) portMACWireFixture {
	t.Helper()
	instance := startServerWithSecondFixture(t, "")
	owner, target := authenticate(t, instance), authenticateSecond(t, instance)
	resources := createRouterInterfaceResources(t, owner)
	return portMACWireFixture{
		instance: instance,
		owner:    map[string]string{"X-Auth-Token": owner.Token()}, target: map[string]string{"X-Auth-Token": target.Token()},
		ownerProject: tokenProjectID(t, owner), targetProject: tokenProjectID(t, target),
		networkID: resources.networkID, subnetID: resources.subnetID,
	}
}

func (f portMACWireFixture) payload(mac, fields string) string {
	if mac != "" {
		fields = `,"mac_address":` + mac + fields
	}
	return fmt.Sprintf(`{"port":{"network_id":%q%s}}`, f.networkID, fields)
}

func (f portMACWireFixture) allocatedPort(t *testing.T) []byte {
	t.Helper()
	return f.send(t, http.MethodPost, portsPath, f.payload(`"02:aa:bb:cc:dd:01"`, fmt.Sprintf(
		`,"fixed_ips":[{"subnet_id":%q,"ip_address":"10.66.0.20"}]`, f.subnetID)), f.owner, http.StatusCreated)
}

func (f portMACWireFixture) list(t *testing.T, auth map[string]string) []byte {
	t.Helper()
	return f.send(t, http.MethodGet, portsPath+"?network_id="+f.networkID, "", auth, http.StatusOK)
}

func (f portMACWireFixture) send(t *testing.T, method, path, payload string, auth map[string]string, want int) []byte {
	t.Helper()
	status, headers, body := request(t, f.instance, method, path, payload, auth)
	require.Equal(t, want, status, "%s %s: %s", method, path, body)
	if status != http.StatusNoContent {
		requireJSON(t, headers)
	}
	if _, authenticated := auth["X-Auth-Token"]; authenticated {
		assert.Equal(t, "no-store", headers.Get("Cache-Control"))
		assert.NotEmpty(t, headers.Get("X-Openstack-Request-Id"))
	}
	return body
}

type portMACWireResult struct {
	ID       string          `json:"id"`
	MAC      string          `json:"mac_address"`
	FixedIPs json.RawMessage `json:"fixed_ips"`
}

func decodePortMACWire(t *testing.T, body []byte) portMACWireResult {
	t.Helper()
	var result struct {
		Port portMACWireResult `json:"port"`
	}
	require.NoError(t, json.Unmarshal(body, &result))
	require.NotEmpty(t, result.Port.ID)
	return result.Port
}
