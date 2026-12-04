package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/stateful_security_group.py#L41-L52
// https://github.com/openstack/neutron/blob/be191840c3d7a746ed33717b74fad1d57cbbbe6b/neutron/db/models/securitygroup.py#L31-L34
func TestGophercloudFiltersLiveSecurityGroupStatefulness(t *testing.T) {
	f := createStatefulFilterFixtures(t)
	up, down := true, false
	list := func(t *testing.T, client *gophercloud.ServiceClient, opts groups.ListOpts, want []groups.SecGroup) {
		t.Helper()
		pages, err := groups.List(client, opts).AllPages(t.Context())
		require.NoError(t, err)
		listed, err := groups.ExtractGroups(pages)
		require.NoError(t, err)
		assert.ElementsMatch(t, want, listed)
	}
	for _, test := range []struct {
		name   string
		client *gophercloud.ServiceClient
		opts   groups.ListOpts
		want   []groups.SecGroup
	}{
		{
			"stateful includes default", f.client, groups.ListOpts{Stateful: &up},
			[]groups.SecGroup{f.defaultGroup, f.boundTrue, f.switchable},
		},
		{"stateless", f.client, groups.ListOpts{Stateful: &down}, []groups.SecGroup{f.boundFalse}},
		{
			"foreign owner hidden", f.client, groups.ListOpts{Stateful: &down, ProjectID: f.foreign.ProjectID},
			[]groups.SecGroup{},
		},
		{"secondary stateless", f.secondary, groups.ListOpts{Stateful: &down}, []groups.SecGroup{f.foreign}},
	} {
		t.Run(test.name, func(t *testing.T) { list(t, test.client, test.opts, test.want) })
	}
	updated, err := groups.Update(t.Context(), f.client, f.switchable.ID, groups.UpdateOpts{Stateful: &down}).Extract()
	require.NoError(t, err)
	want := f.switchable
	want.Stateful = false
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	t.Run("updated stateful list", func(t *testing.T) {
		list(t, f.client, groups.ListOpts{Stateful: &up}, []groups.SecGroup{f.defaultGroup, f.boundTrue})
	})
	t.Run("updated stateless list", func(t *testing.T) {
		list(t, f.client, groups.ListOpts{Stateful: &down}, []groups.SecGroup{f.boundFalse, *updated})
	})
	current, err := groups.Get(t.Context(), f.client, f.switchable.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, updated, current)
	for _, group := range []groups.SecGroup{f.defaultGroup, f.boundTrue, f.boundFalse} {
		current, err := groups.Get(t.Context(), f.client, group.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &group, current)
	}
	for _, port := range f.boundPorts {
		current, err := ports.Get(t.Context(), f.client, port.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &port, current)
	}
}

// https://github.com/openstack/neutron/blob/be191840c3d7a746ed33717b74fad1d57cbbbe6b/neutron/api/api_common.py#L77-L123
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L221-L250
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/converters.py#L29-L42
// Empty query rejection belongs to SandStack's supported empty-filter subset.
func TestNeutronStatefulGroupFiltersUseBooleanORAndPreserveOwnerPrecedence(t *testing.T) {
	f := createStatefulFilterFixtures(t)
	read := func(t *testing.T, token string, query url.Values) []groups.SecGroup {
		t.Helper()
		status, headers, body := request(t, f.instance, http.MethodGet, securityGroupsPath+"?"+query.Encode(), "",
			map[string]string{"X-Auth-Token": token})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var response struct {
			Groups []groups.SecGroup `json:"security_groups"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		require.NotNil(t, response.Groups)
		var topLevel map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &topLevel))
		assert.Len(t, topLevel, 1)
		assert.NotContains(t, topLevel, "security_groups_links")
		return response.Groups
	}
	stateful := []groups.SecGroup{f.defaultGroup, f.boundTrue, f.switchable}
	all := append(append([]groups.SecGroup{}, stateful...), f.boundFalse)
	for _, literal := range []string{"1", "t", "TRUE", " on ", "y", "Yes", "\x1ctrue\x1f"} {
		assert.ElementsMatch(t, stateful, read(t, f.primaryToken, url.Values{"stateful": {literal}}))
	}
	for _, literal := range []string{"0", "f", "FALSE", " off ", "n", "No", "\x1cfalse\x1f"} {
		assert.Equal(t, []groups.SecGroup{f.boundFalse}, read(t, f.primaryToken, url.Values{"stateful": {literal}}))
	}
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []groups.SecGroup
	}{
		{"true then false OR", url.Values{"stateful": {"true", "false"}}, f.primaryToken, all},
		{"false then true OR", url.Values{"stateful": {"false", "true"}}, f.primaryToken, all},
		{
			"other selectors and project precedence", url.Values{
				"stateful": {"true", "false"}, "id": {f.boundTrue.ID}, "name": {f.boundTrue.Name},
				"description": {f.boundTrue.Description}, "tags": {"selected"},
				"project_id": {f.boundTrue.ProjectID}, "tenant_id": {f.foreign.ProjectID},
			}, f.primaryToken, []groups.SecGroup{f.boundTrue},
		},
		{
			"foreign project takes precedence", url.Values{
				"stateful": {"false"}, "project_id": {f.foreign.ProjectID}, "tenant_id": {f.boundFalse.ProjectID},
			}, f.primaryToken, []groups.SecGroup{},
		},
		{"secondary stateless", url.Values{"stateful": {"false"}}, f.secondaryToken, []groups.SecGroup{f.foreign}},
	} {
		t.Run(test.name, func(t *testing.T) { assert.ElementsMatch(t, test.want, read(t, test.token, test.query)) })
	}
	for _, invalid := range []string{"", "maybe", "\x1cmaybe\x1f"} {
		message, err := json.Marshal("Invalid input for operation: '" + invalid + "' cannot be converted to boolean.")
		require.NoError(t, err)
		expected := `{"NeutronError":{"type":"InvalidInput","message":` + string(message) + `,"detail":""}}`
		for _, values := range [][]string{{invalid}, {"true", invalid}, {invalid, "false"}} {
			status, headers, body := request(t, f.instance, http.MethodGet,
				securityGroupsPath+"?"+url.Values{"stateful": values}.Encode(), "", map[string]string{"X-Auth-Token": f.primaryToken})
			require.Equal(t, http.StatusBadRequest, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, expected, string(body))
		}
	}
	for _, group := range all {
		current, err := groups.Get(t.Context(), f.client, group.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &group, current)
	}
	for _, port := range f.boundPorts {
		current, err := ports.Get(t.Context(), f.client, port.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &port, current)
	}
}

type statefulFilterFixtures struct {
	instance                                                 *httptest.Server
	client, secondary                                        *gophercloud.ServiceClient
	primaryToken, secondaryToken                             string
	defaultGroup, boundTrue, boundFalse, switchable, foreign groups.SecGroup
	boundPorts                                               []ports.Port
}

func createStatefulFilterFixtures(t *testing.T) statefulFilterFixtures {
	t.Helper()
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	secondary, err := openstack.NewNetworkV2(second, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	create := func(client *gophercloud.ServiceClient, name string, stateful bool) groups.SecGroup {
		t.Helper()
		group, err := groups.Create(t.Context(), client, groups.CreateOpts{
			Name: name, Description: "stateful%2F+ description", Stateful: &stateful,
		}).Extract()
		require.NoError(t, err)
		return *group
	}
	f := statefulFilterFixtures{
		instance: instance, client: resources.service, secondary: secondary,
		primaryToken: provider.Token(), secondaryToken: second.Token(),
		boundTrue:  create(resources.service, "bound stateful", true),
		boundFalse: create(resources.service, "bound stateless", false),
		switchable: create(resources.service, "unbound switchable", true),
		foreign:    create(secondary, "foreign stateless", false),
	}
	pages, err := groups.List(f.client, groups.ListOpts{
		Name: "default", ProjectID: tokenProjectID(t, provider),
	}).AllPages(t.Context())
	require.NoError(t, err)
	defaults, err := groups.ExtractGroups(pages)
	require.NoError(t, err)
	require.Len(t, defaults, 1)
	f.defaultGroup = defaults[0]
	assert.True(t, f.defaultGroup.Stateful)
	for _, group := range []groups.SecGroup{f.boundTrue, f.boundFalse} {
		bound := []string{group.ID}
		port, err := ports.Create(t.Context(), f.client, ports.CreateOpts{
			NetworkID: resources.networkID, SecurityGroups: &bound,
		}).Extract()
		require.NoError(t, err)
		f.boundPorts = append(f.boundPorts, *port)
	}
	require.NoError(t, attributestags.Add(t.Context(), f.client, "security-groups", f.boundTrue.ID, "selected").ExtractErr())
	group, err := groups.Get(t.Context(), f.client, f.boundTrue.ID).Extract()
	require.NoError(t, err)
	f.boundTrue = *group
	return f
}
