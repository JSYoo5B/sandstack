package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/security_groups_port_filtering.py#L19-L41
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/extensions.py#L454-L492
func TestGophercloudDiscoversPortSecurityGroupFiltering(t *testing.T) {
	f := createPortSecurityGroupFilterFixtures(t)
	ctx := t.Context()
	const alias = "port-security-groups-filtering"

	capability, err := extensions.Get(ctx, f.client, alias).Extract()

	require.NoError(t, err)
	assert.Equal(t, "Port filtering on security groups", capability.Name)
	assert.Equal(t, alias, capability.Alias)
	assert.Equal(t, "Provides security groups filtering when listing ports", capability.Description)
	assert.Equal(t, "2018-01-09T09:00:00-00:00", capability.Updated)
	assert.Empty(t, capability.Links)
	pages, err := extensions.List(f.client).AllPages(ctx)
	require.NoError(t, err)
	listed, err := extensions.ExtractExtensions(pages)
	require.NoError(t, err)
	aliases := make([]string, len(listed))
	position := -1
	for i, item := range listed {
		aliases[i] = item.Alias
		if item.Alias == alias {
			require.Equal(t, -1, position, "the capability must be advertised once")
			position = i
			assert.Equal(t, *capability, item.Extension)
		}
	}
	require.Greater(t, position, 0)
	require.Less(t, position, len(aliases)-1)
	assert.Equal(t, []string{"router_availability_zone", alias, "security-groups-remote-address-group"}, aliases[position-1:position+2])
	status, headers, body := request(t, f.instance, http.MethodGet, networkExtensionsPath+"/"+alias, "",
		map[string]string{"X-Auth-Token": f.primaryToken})
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"extension":{"name":"Port filtering on security groups",`+
		`"alias":"port-security-groups-filtering","description":"Provides security groups filtering when listing ports",`+
		`"updated":"2018-01-09T09:00:00-00:00","links":[]}}`, string(body))
	status, headers, body = request(t, f.instance, http.MethodGet, networkExtensionsPath, "",
		map[string]string{"X-Auth-Token": f.primaryToken})
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	var wire struct {
		Extensions []struct {
			Alias string `json:"alias"`
		} `json:"extensions"`
	}
	require.NoError(t, json.Unmarshal(body, &wire))
	rawAliases := make([]string, len(wire.Extensions))
	for i, item := range wire.Extensions {
		rawAliases[i] = item.Alias
	}
	assert.Equal(t, aliases, rawAliases)
	for _, test := range []struct {
		name   string
		groups []string
		want   []ports.Port
	}{
		{"one group", []string{f.groupA.ID}, []ports.Port{f.a, f.ab}},
		{"ANY group without duplicate ports", []string{f.groupA.ID, f.groupB.ID}, []ports.Port{f.a, f.b, f.ab}},
	} {
		t.Run(test.name, func(t *testing.T) {
			pages, err := ports.List(f.client, ports.ListOpts{SecurityGroups: test.groups}).AllPages(t.Context())
			require.NoError(t, err)
			matched, err := ports.ExtractPorts(pages)
			require.NoError(t, err)
			assert.ElementsMatch(t, test.want, matched)
		})
	}
}
