package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNeutronRefusesAForeignOwnerOfABulkRuleFirst(t *testing.T) {
	instance := startServer(t, "")
	const fault = `{"security_group_id":"x","direction":"up"`

	for body, want := range map[string]string{
		`[` + fault + `,"tenant_id":"other"}]`:                "Specifying 'project_id' other than the authenticated project",
		`[` + fault + `},` + fault + `,"tenant_id":"other"}]`: "Invalid input for direction. Reason: ",
	} {
		status, _, data := request(t, instance, http.MethodPost, "/network/v2.0/security-group-rules",
			`{"security_group_rules":`+body+`}`, map[string]string{"X-Auth-Token": authenticate(t, instance).Token()})

		assert.Equal(t, http.StatusBadRequest, status)
		assert.Contains(t, string(data), want)
	}
}

// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/attributes.py
func TestNeutronReportsAFaultyOwnerInAttributeOrder(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	long := strings.Repeat("a", 256)
	const network = `"network_id":"` + fixtureNetworkID + `","network_type":"vlan"`

	for name, test := range map[string]struct{ path, resource, attributes, reported string }{
		"subnet pool":         {"subnetpools", "subnetpool", `"name":{},"prefixes":[]`, "name"},
		"subnet pool prefix":  {"subnetpools", "subnetpool", `"name":"a","prefixes":7`, "tenant_id"},
		"address group":       {"address-groups", "address_group", `"name":{}`, "name"},
		"address group list":  {"address-groups", "address_group", `"name":"a","addresses":7`, "project_id"},
		"address scope":       {"address-scopes", "address_scope", `"name":"a","shared":"x","ip_version":4`, "tenant_id"},
		"trunk":               {"trunks", "trunk", `"name":{},"port_id":"x"`, "name"},
		"trunk port":          {"trunks", "trunk", `"port_id":"x"`, "tenant_id"},
		"QoS policy":          {"qos/policies", "policy", `"name":{}`, "name"},
		"segment":             {"segments", "segment", network + `,"name":{}`, "tenant_id"},
		"security group rule": {"security-group-rules", "security_group_rule", `"security_group_id":"x","direction":"up"`, "direction"},
	} {
		for kind, owner := range map[string]string{"no text": `{"a":1}`, "too long": `"` + long + `"`} {
			t.Run(name+" "+kind, func(t *testing.T) {
				body := `{"` + test.resource + `":{` + test.attributes + `,"tenant_id":` + owner + `}}`
				create := func(token string) string {
					status, _, data := request(t, instance, http.MethodPost, "/network/v2.0/"+test.path, body,
						map[string]string{"X-Auth-Token": token})
					assert.Equal(t, http.StatusBadRequest, status)
					return string(data)
				}

				assert.Contains(t, create(admin), "Invalid input for "+test.reported+". Reason: ")
				assert.Contains(t, create(member), "Specifying 'project_id' other than the authenticated project")
			})
		}
	}
}
