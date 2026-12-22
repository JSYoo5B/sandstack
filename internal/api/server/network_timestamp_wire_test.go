package server_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/timestamp.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/timestamp/timestamp_db.py#L65-L96
func TestNeutronStandardAttributeResourcesCarryTimestampsWire(t *testing.T) {
	instance := startServer(t, "")
	token := issueAdminToken(t, instance, "").ID
	create := func(collection, body string) string {
		return createPolicyNetworkResource(t, instance, networkPath+"/v2.0/"+collection, body, token)
	}
	network := create("networks", `{"network":{"name":"timed"}}`)
	create("subnets", `{"subnet":{"network_id":"`+network+`","ip_version":4,"cidr":"10.20.0.0/24"}}`)
	port := create("ports", `{"port":{"network_id":"`+network+`"}}`)
	create("routers", `{"router":{}}`)
	group := create("security-groups", `{"security_group":{"name":"timed"}}`)
	create("security-group-rules",
		`{"security_group_rule":{"security_group_id":"`+group+`","direction":"ingress","ethertype":"IPv4"}}`)
	create("floatingips", `{"floatingip":{"floating_network_id":"`+externalNetworkID+`"}}`)
	create("subnetpools", `{"subnetpool":{"name":"timed","prefixes":["10.64.0.0/16"]}}`)
	create("address-groups", `{"address_group":{"name":"timed"}}`)
	create("trunks", `{"trunk":{"port_id":"`+port+`"}}`)
	create("qos/policies", `{"policy":{"name":"timed"}}`)

	for collection, key := range map[string]string{
		"networks": "networks", "subnets": "subnets", "ports": "ports", "routers": "routers",
		"security-groups": "security_groups", "security-group-rules": "security_group_rules",
		"floatingips": "floatingips", "subnetpools": "subnetpools", "address-groups": "address_groups",
		"trunks": "trunks", "qos/policies": "policies",
	} {
		status, body := networkPolicySend(t, instance, http.MethodGet, networkPath+"/v2.0/"+collection, "", token)

		require.Equal(t, http.StatusOK, status, "%s", body)
		var response map[string][]struct {
			CreatedAt string `json:"created_at"`
			UpdatedAt string `json:"updated_at"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		require.NotEmpty(t, response[key], collection)
		for _, item := range response[key] {
			created, err := time.Parse("2006-01-02T15:04:05Z", item.CreatedAt)
			require.NoError(t, err, collection)
			updated, err := time.Parse("2006-01-02T15:04:05Z", item.UpdatedAt)
			require.NoError(t, err, collection)
			assert.False(t, updated.Before(created), collection)
		}
	}
}

func TestNeutronDiscoversResourceTimestampsWire(t *testing.T) {
	wire := newNeutronWire(t)

	status, body := wire.call(http.MethodGet, networkExtensionsPath+"/standard-attr-timestamp", "")

	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"extension":{"name":"Resource timestamps","alias":"standard-attr-timestamp",`+
		`"description":"Adds created_at and updated_at fields to all Neutron resources that have `+
		`Neutron standard attributes.","updated":"2016-09-12T10:00:00-00:00","links":[]}}`, string(body))
}
