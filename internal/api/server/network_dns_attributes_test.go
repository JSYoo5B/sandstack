package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/dns"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/common/ovn/extensions.py#L130-L147
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L275-L285
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L147-L155
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/dns_db.py#L68-L86
func TestGophercloudDNSAttributesAreAcceptedButNotStored(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	client := resources.service
	ctx := t.Context()
	name, domain := "renamed", "changed.example."

	integration, err := extensions.Get(ctx, client, "dns-integration").Extract()
	require.NoError(t, err)
	var network, updatedNetwork struct {
		networks.Network
		dns.NetworkDNSExt
	}
	require.NoError(t, networks.Create(ctx, client, dns.NetworkCreateOptsExt{
		CreateOptsBuilder: networks.CreateOpts{Name: "dns"}, DNSDomain: "example.org.",
	}).ExtractInto(&network))
	require.NoError(t, networks.Update(ctx, client, network.ID, dns.NetworkUpdateOptsExt{
		UpdateOptsBuilder: networks.UpdateOpts{}, DNSDomain: &domain,
	}).ExtractInto(&updatedNetwork))
	var port, updatedPort struct {
		ports.Port
		dns.PortDNSExt
	}
	require.NoError(t, ports.Create(ctx, client, dns.PortCreateOptsExt{
		CreateOptsBuilder: ports.CreateOpts{NetworkID: network.ID}, DNSName: "web",
	}).ExtractInto(&port))
	require.NoError(t, ports.Update(ctx, client, port.ID, dns.PortUpdateOptsExt{
		UpdateOptsBuilder: ports.UpdateOpts{}, DNSName: &name,
	}).ExtractInto(&updatedPort))
	var floatingIP struct {
		floatingips.FloatingIP
		dns.FloatingIPDNSExt
	}
	require.NoError(t, floatingips.Create(ctx, client, dns.FloatingIPCreateOptsExt{
		CreateOptsBuilder: floatingips.CreateOpts{FloatingNetworkID: resources.externalNetworkID},
		DNSName:           "web", DNSDomain: "example.org.",
	}).ExtractInto(&floatingIP))
	_, filterErr := ports.List(client, dns.PortListOptsExt{
		ListOptsBuilder: ports.ListOpts{}, DNSName: "web",
	}).AllPages(ctx)

	assert.Equal(t, "DNS Integration", integration.Name)
	assert.Empty(t, network.DNSDomain)
	assert.Empty(t, updatedNetwork.DNSDomain)
	assert.Equal(t, network.RevisionNumber, updatedNetwork.RevisionNumber)
	assert.Empty(t, port.DNSName)
	assert.Empty(t, port.DNSAssignment)
	assert.Empty(t, updatedPort.DNSName)
	assert.Equal(t, port.RevisionNumber, updatedPort.RevisionNumber)
	assert.Empty(t, floatingIP.DNSName)
	assert.Empty(t, floatingIP.DNSDomain)
	assert.True(t, gophercloud.ResponseCodeIs(filterErr, http.StatusBadRequest), "%v", filterErr)
}

// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/dns.py#L68-L101
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/validators/dns.py#L23-L208
func TestDNSAttributeValidationWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	token := provider.Token()
	external := createFloatingIPResources(t, provider).externalNetworkID
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, token)
	portID := createPolicyNetworkResource(t, instance, portsPath, `{"port":{"network_id":"`+networkID+`"}}`, token)
	floatingIPID := createPolicyNetworkResource(t, instance, floatingIPsPath,
		`{"floatingip":{"floating_network_id":"`+external+`"}}`, token)
	port := func(attributes string) string {
		return `{"port":{"network_id":"` + networkID + `",` + attributes + `}}`
	}
	floatingIP := func(attributes string) string {
		return `{"floatingip":{"floating_network_id":"` + external + `",` + attributes + `}}`
	}
	invalid := func(attribute, reason string) string {
		return "Invalid input for " + attribute + ". Reason: " + reason + "."
	}
	malformed := func(attribute, value, reason string) string {
		return invalid(attribute, "'"+value+"' not a valid PQDN or FQDN. Reason: "+reason)
	}
	const labelRule = "must be 1-63 characters long, each of which can only be alphanumeric or a hyphen"
	label := strings.Repeat("a", 63)
	longName := strings.Join([]string{label, label, label, label[:61]}, ".")
	badRequest, invalidInput := "HTTPBadRequest", "InvalidInput"

	for _, test := range []struct {
		method, path, body, kind, message string
	}{
		{http.MethodPost, portsPath, port(`"dns_name":5`),
			invalidInput, "Invalid input for operation: Input value 5 must be string type."},
		{http.MethodPut, portsPath + "/" + portID, `{"port":{"dns_name":null}}`,
			invalidInput, "Invalid input for operation: Input value None must be string type."},
		{http.MethodPost, portsPath, port(`"dns_name":"-Web"`),
			badRequest, malformed("dns_name", "-web", "Name '-web' must not start or end with a hyphen")},
		{http.MethodPost, portsPath, port(`"dns_name":"a..b"`),
			badRequest, malformed("dns_name", "a..b", "Encountered an empty component")},
		{http.MethodPost, portsPath, port(`"dns_name":"under_score"`),
			badRequest, malformed("dns_name", "under_score", "Name 'under_score' "+labelRule)},
		{http.MethodPost, portsPath, port(`"dns_name":"` + label + `a"`),
			badRequest, malformed("dns_name", label+"a", "Name '"+label+"a' "+labelRule)},
		{http.MethodPost, portsPath, port(`"dns_name":"web.10"`),
			badRequest, malformed("dns_name", "web.10", "TLD '10' must not be all numeric")},
		{http.MethodPost, portsPath, port(`"dns_name":"` + longName + `.bb"`),
			badRequest, malformed("dns_name", longName+".bb",
				"'"+longName+".bb' exceeds the 255 character FQDN limit")},
		{http.MethodPost, portsPath, port(`"dns_domain":"example.org"`),
			badRequest, invalid("dns_domain", "'example.org' is not a FQDN")},
		{http.MethodPost, portsPath, port(`"dns_assignment":[]`),
			badRequest, "Attribute 'dns_assignment' not allowed in POST"},
		{http.MethodPut, portsPath + "/" + portID, `{"port":{"dns_assignment":[]}}`,
			badRequest, "Cannot update read-only attribute dns_assignment"},
		{http.MethodPost, networksPath, `{"network":{"dns_name":"web"}}`,
			badRequest, "Unrecognized attribute(s) 'dns_name'"},
		{http.MethodPost, networksPath, `{"networks":[{"name":"a"},{"dns_domain":"example.org"}]}`,
			badRequest, invalid("dns_domain", "'example.org' is not a FQDN")},
		{http.MethodPut, networksPath + "/" + networkID, `{"network":{"dns_domain":"` + longName + `."}}`,
			badRequest, invalid("dns_domain", "'"+longName+".' contains 254 characters. Adding a sub-domain "+
				"will cause it to exceed the maximum length of a FQDN of '255'")},
		{http.MethodPost, floatingIPsPath, floatingIP(`"dns_name":"web.","dns_domain":"example.org."`),
			badRequest, invalid("dns_name", "'web.' is a FQDN. It should be a relative domain name")},
		{http.MethodPost, floatingIPsPath, floatingIP(`"dns_name":"` + longName + `"`),
			badRequest, invalid("dns_name", "'"+longName+"' contains 253 characters. Adding a domain name "+
				"will cause it to exceed the maximum length of a FQDN of '255'")},
		{http.MethodPost, floatingIPsPath, floatingIP(`"dns_domain":"<owner>."`),
			badRequest, malformed("dns_domain", "<owner>.", "Name '<owner>' "+labelRule)},
		{http.MethodPut, floatingIPsPath + "/" + floatingIPID, `{"floatingip":{"dns_name":"web"}}`,
			badRequest, "Cannot update read-only attribute dns_name"},
		{http.MethodGet, portsPath + "?dns_name=web", "",
			badRequest, "['dns_name'] is invalid attribute for filtering"},
		{http.MethodGet, networksPath + "?dns_domain=example.org.", "",
			badRequest, "['dns_domain'] is invalid attribute for filtering"},
	} {
		status, body := networkPolicySend(t, instance, test.method, test.path, test.body, token)

		assert.Equal(t, http.StatusBadRequest, status, "%s: %s", test.body, body)
		assert.JSONEq(t, neutronErrorBody(test.kind, test.message), string(body), test.body)
	}
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/dns_db.py#L68-L86
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/extensions/dns_integration.py#L272-L340
func TestDNSAttributesWithoutExtensionDriverWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	token := provider.Token()
	external := createFloatingIPResources(t, provider).externalNetworkID
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, token)

	for _, test := range []struct {
		path, resource, attributes string
		reported                   map[string]string
	}{
		{networksPath, "network", `"dns_domain":""`, nil},
		{networksPath, "network", `"dns_domain":"<Project_ID>.example.org."`, nil},
		{portsPath, "port", `"network_id":"` + networkID + `","dns_name":""`, nil},
		{portsPath, "port", `"network_id":"` + networkID + `","dns_name":"Web.example.org.","dns_domain":"example.org."`, nil},
		{floatingIPsPath, "floatingip", `"floating_network_id":"` + external + `","dns_name":"web","dns_domain":"example.org."`,
			map[string]string{"dns_name": `""`, "dns_domain": `""`}},
		{floatingIPsPath, "floatingip", `"floating_network_id":"` + external + `","dns_name":"web"`,
			map[string]string{"dns_name": `""`, "dns_domain": `""`}},
	} {
		status, created := networkPolicySend(t, instance, http.MethodPost, test.path,
			`{"`+test.resource+`":{`+test.attributes+`}}`, token)
		require.Equal(t, http.StatusCreated, status, "%s: %s", test.attributes, created)
		var body map[string]map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(created, &body))
		var id string
		require.NoError(t, json.Unmarshal(body[test.resource]["id"], &id))
		status, shown := networkPolicySend(t, instance, http.MethodGet, test.path+"/"+id, "", token)
		require.Equal(t, http.StatusOK, status, "%s", shown)

		for _, response := range [][]byte{created, shown} {
			var decoded map[string]map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(response, &decoded))
			for _, attribute := range []string{"dns_name", "dns_domain", "dns_assignment"} {
				value, found := decoded[test.resource][attribute]
				expected, reported := test.reported[attribute]
				assert.Equal(t, reported, found, "%s: %s", test.attributes, attribute)
				assert.Equal(t, expected, string(value), "%s: %s", test.attributes, attribute)
			}
		}
	}
}
