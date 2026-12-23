package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/pecan_wsgi/controllers/resource.py#L76-L85
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/v2/base.py#L566-L570
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/api_common.py#L486-L494
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/api_common.py#L524-L536
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/resource.py#L65-L98
func TestNeutronRejectsSecurityResourceDeleteBodies(t *testing.T) {
	for _, resource := range []string{"group", "rule", "network"} {
		t.Run(resource, func(t *testing.T) {
			for _, payload := range []struct {
				name, body string
				escaped    bool
			}{
				{name: "object", body: `{}`},
				{name: "whitespace escaped ID", body: " \t\n", escaped: true},
			} {
				t.Run(payload.name, func(t *testing.T) {
					instance := startServer(t, "")
					provider := authenticate(t, instance)
					resources := createRouterInterfaceResources(t, provider)
					client, ctx := resources.service, t.Context()
					auth := map[string]string{"X-Auth-Token": provider.Token()}
					group, err := groups.Create(ctx, client, groups.CreateOpts{Name: "delete body guard"}).Extract()
					require.NoError(t, err)
					require.Len(t, group.Rules, 2)
					id, path := group.ID, securityGroupsPath
					var rule *rules.SecGroupRule
					var network *networks.Network
					switch resource {
					case "rule":
						rule, err = rules.Create(ctx, client, rules.CreateOpts{
							SecGroupID: group.ID, Direction: rules.DirIngress, EtherType: rules.EtherType4,
							Protocol: rules.ProtocolTCP, PortRangeMin: 22, PortRangeMax: 22,
						}).Extract()
						require.NoError(t, err)
						id, path = rule.ID, securityGroupRulesPath
					case "network":
						network, err = networks.Create(ctx, client, networks.CreateOpts{Name: "delete body guard"}).Extract()
						require.NoError(t, err)
						id, path = network.ID, networksPath
					}
					baselineGroup, err := groups.Get(ctx, client, group.ID).Extract()
					require.NoError(t, err)
					if payload.escaped {
						id = strings.Replace(id, "-", "%2D", 1)
					}

					status, headers, body := request(t, instance, http.MethodDelete, path+"/"+id, payload.body, auth)

					assert.Equal(t, http.StatusBadRequest, status, "%s", body)
					retainedGroup, err := groups.Get(ctx, client, group.ID).Extract()
					require.NoError(t, err)
					assert.Equal(t, baselineGroup, retainedGroup)
					if rule != nil {
						retained, err := rules.Get(ctx, client, rule.ID).Extract()
						require.NoError(t, err)
						assert.Equal(t, rule, retained)
					}
					requireJSON(t, headers)
					assert.Equal(t, "no-store", headers.Get("Cache-Control"))
					expected := neutronErrorBody("HTTPBadRequest", "Request body is not supported in DELETE.")
					if payload.name != "object" && resource != "network" {
						expected = neutronErrorBody("MalformedRequestBody", "Malformed request body: Cannot understand JSON.")
					}
					assert.JSONEq(t, expected, string(body))
					for _, defaultRule := range group.Rules {
						retained, err := rules.Get(ctx, client, defaultRule.ID).Extract()
						require.NoError(t, err)
						assert.Equal(t, defaultRule.ID, retained.ID)
						assert.Equal(t, group.ID, retained.SecGroupID)
					}
					switch resource {
					case "group":
						require.NoError(t, groups.Delete(ctx, client, id).ExtractErr())
						_, err = groups.Get(ctx, client, group.ID).Extract()
						assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
						for _, deleted := range group.Rules {
							_, err := rules.Get(ctx, client, deleted.ID).Extract()
							assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
						}
					case "rule":
						require.NoError(t, rules.Delete(ctx, client, id).ExtractErr())
						_, err = rules.Get(ctx, client, rule.ID).Extract()
						assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
						remaining, err := groups.Get(ctx, client, group.ID).Extract()
						require.NoError(t, err)
						assert.Equal(t, withoutRevisionState(group), withoutRevisionState(remaining))
					case "network":
						retained, err := networks.Get(ctx, client, network.ID).Extract()
						require.NoError(t, err)
						assert.Equal(t, network, retained)
						require.NoError(t, networks.Delete(ctx, client, id).ExtractErr())
						_, err = networks.Get(ctx, client, network.ID).Extract()
						assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
					}
				})
			}
		})
	}
}
