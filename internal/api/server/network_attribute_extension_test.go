package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudDiscoversNeutronAttributeExtensions(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)

	for _, alias := range []string{
		"availability_zone_filter", "fip-port-details",
		"security-groups-normalized-cidr", "security-groups-rules-belongs-to-default-sg",
	} {
		t.Run(alias, func(t *testing.T) {
			extension, err := extensions.Get(t.Context(), client, alias).Extract()

			require.NoError(t, err)
			assert.Equal(t, alias, extension.Alias)
		})
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/securitygroups_db.py
func TestSecurityGroupRuleExtensionAttributesWire(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}
	groupStatus, _, groupBody := request(t, instance, http.MethodPost, securityGroupsPath,
		`{"security_group":{"name":"attributes"}}`, auth)
	require.Equal(t, http.StatusCreated, groupStatus, "%s", groupBody)
	var group struct {
		SecurityGroup struct {
			ID string `json:"id"`
		} `json:"security_group"`
	}
	require.NoError(t, json.Unmarshal(groupBody, &group))

	status, _, body := request(t, instance, http.MethodPost, securityGroupRulesPath,
		`{"security_group_rule":{"security_group_id":"`+group.SecurityGroup.ID+
			`","direction":"ingress","ethertype":"IPv4","remote_ip_prefix":"192.0.2.7/24"}}`, auth)

	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		Rule map[string]any `json:"security_group_rule"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	assert.Equal(t, "192.0.2.0/24", created.Rule["normalized_cidr"])
	assert.Contains(t, created.Rule, "belongs_to_default_sg")
}
