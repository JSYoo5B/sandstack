package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/standardattrdescription.py#L22-L27
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestGophercloudManagesSecurityGroupDescriptionWithoutChangingRules(t *testing.T) {
	instance := startServer(t, "")
	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	client, ctx := resources.service, t.Context()
	const description = "설명%2F+ group\n "
	created, err := groups.Create(ctx, client, groups.CreateOpts{Name: "described group", Description: description}).Extract()
	require.NoError(t, err)
	assert.Equal(t, description, created.Description)
	require.Len(t, created.Rules, 2)
	bound := []string{created.ID}
	port, err := ports.Create(ctx, client, ports.CreateOpts{NetworkID: resources.networkID, SecurityGroups: &bound}).Extract()
	require.NoError(t, err)
	_, err = attributestags.ReplaceAll(ctx, client, "security-groups", created.ID,
		attributestags.ReplaceAllOpts{Tags: []string{"kept"}}).Extract()
	require.NoError(t, err)
	baseline, err := groups.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	ruleViews := make([]rules.SecGroupRule, 0, len(baseline.Rules))
	for _, rule := range baseline.Rules {
		read, err := rules.Get(ctx, client, rule.ID).Extract()
		require.NoError(t, err)
		ruleViews = append(ruleViews, *read)
	}
	list := func(description string) []groups.SecGroup {
		t.Helper()
		pages, err := groups.List(client, groups.ListOpts{Description: description}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := groups.ExtractGroups(pages)
		require.NoError(t, err)
		return listed
	}

	assert.Equal(t, []groups.SecGroup{*baseline}, list(description))

	next := "changed%31+ 설명"
	updated, err := groups.Update(ctx, client, baseline.ID, groups.UpdateOpts{Description: &next}).Extract()
	require.NoError(t, err)
	want := *baseline
	want.Description = next
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	assert.Empty(t, list(description))
	assert.Equal(t, withoutRevisionState([]groups.SecGroup{want}), withoutRevisionState(list(next)))
	updated, err = groups.Update(ctx, client, baseline.ID, groups.UpdateOpts{Name: "renamed group"}).Extract()
	require.NoError(t, err)
	want.Name = "renamed group"
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	empty := ""
	updated, err = groups.Update(ctx, client, baseline.ID, groups.UpdateOpts{Description: &empty}).Extract()
	require.NoError(t, err)
	want.Description = ""
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(updated))
	read, err := groups.Get(ctx, client, baseline.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, updated, read)
	for _, rule := range ruleViews {
		current, err := rules.Get(ctx, client, rule.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &rule, current)
	}
	currentPort, err := ports.Get(ctx, client, port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, port, currentPort)
}

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/validators/__init__.py#L318-L337
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/attributes.py#L208-L237
func TestNeutronSecurityGroupDescriptionValidationPreservesRules(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	client, ctx := resources.service, t.Context()
	baseline, err := groups.Create(ctx, client, groups.CreateOpts{Name: "preserved"}).Extract()
	require.NoError(t, err)
	bound := []string{baseline.ID}
	_, err = ports.Create(ctx, client, ports.CreateOpts{NetworkID: resources.networkID, SecurityGroups: &bound}).Extract()
	require.NoError(t, err)
	allGroups := func() []groups.SecGroup {
		t.Helper()
		pages, err := groups.List(client, groups.ListOpts{}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := groups.ExtractGroups(pages)
		require.NoError(t, err)
		return listed
	}
	allRules := func() []rules.SecGroupRule {
		t.Helper()
		pages, err := rules.List(client, rules.ListOpts{}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := rules.ExtractRules(pages)
		require.NoError(t, err)
		return listed
	}
	allPorts := func() []ports.Port {
		t.Helper()
		pages, err := ports.List(client, ports.ListOpts{}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := ports.ExtractPorts(pages)
		require.NoError(t, err)
		return listed
	}
	initialGroups, initialRules, initialPorts := allGroups(), allRules(), allPorts()
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	path := securityGroupsPath + "/" + baseline.ID
	status, headers, body := request(t, instance, http.MethodGet, path, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	var wire struct {
		Group map[string]json.RawMessage `json:"security_group"`
	}
	require.NoError(t, json.Unmarshal(body, &wire))
	require.Contains(t, wire.Group, "description")
	assert.JSONEq(t, `""`, string(wire.Group["description"]))
	tooLong := strings.Repeat("한", 256)
	for _, invalid := range []struct{ name, value, reason string }{
		{"null", "null", "'None' is not a valid string"},
		{"number", "42", "'42' is not a valid string"},
		{"array", "[]", "'[]' is not a valid string"},
		{"too many code points", fmt.Sprintf("%q", tooLong), "'" + tooLong + "' exceeds maximum length of 255"},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			expected := fmt.Sprintf(`{"NeutronError":{"type":"HTTPBadRequest","message":%q,"detail":""}}`,
				"Invalid input for description. Reason: "+invalid.reason+".")
			for _, operation := range []struct{ method, path string }{{http.MethodPost, securityGroupsPath}, {http.MethodPut, path}} {
				status, headers, body := request(t, instance, operation.method, operation.path,
					fmt.Sprintf(`{"security_group":{"name":"must not change","description":%s}}`, invalid.value), auth)
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
				requireJSON(t, headers)
				assert.JSONEq(t, expected, string(body))
				assert.ElementsMatch(t, initialGroups, allGroups())
				assert.ElementsMatch(t, initialRules, allRules())
				assert.ElementsMatch(t, initialPorts, allPorts())
			}
		})
	}
	atLimit := strings.Repeat("한", 255)
	status, headers, body = request(t, instance, http.MethodPost, securityGroupsPath,
		fmt.Sprintf(`{"security_group":{"name":"boundary","description":%q}}`, atLimit), auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	requireJSON(t, headers)
	var response struct {
		Group groups.SecGroup `json:"security_group"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	assert.Equal(t, atLimit, response.Group.Description)
	require.Len(t, response.Group.Rules, 2)
	for _, description := range []string{atLimit, strings.Repeat("e\u0301", 127) + " ", " \t설명%2F+\n ", ""} {
		status, headers, body := request(t, instance, http.MethodPut, path,
			fmt.Sprintf(`{"security_group":{"description":%q}}`, description), auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		require.NoError(t, json.Unmarshal(body, &response))
		want := *baseline
		want.Description = description
		assert.Equal(t, withoutRevisionState(want), withoutRevisionState(response.Group))
		current, err := groups.Get(ctx, client, baseline.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(current))
		assert.ElementsMatch(t, initialPorts, allPorts())
		for _, rule := range baseline.Rules {
			current, err := rules.Get(ctx, client, rule.ID).Extract()
			require.NoError(t, err)
			for _, original := range initialRules {
				if original.ID == rule.ID {
					assert.Equal(t, &original, current)
				}
			}
		}
	}
}

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/api_common.py#L77-L145
// Empty-description filtering is SandStack's supported empty-string subset.
func TestNeutronSecurityGroupDescriptionFiltersAndAccess(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client, ctx := newBootClients(t, instance).network, t.Context()
	const literal = "literal%2F+ description"
	create := func(name, description string) *groups.SecGroup {
		t.Helper()
		group, err := groups.Create(ctx, client, groups.CreateOpts{Name: name, Description: description}).Extract()
		require.NoError(t, err)
		return group
	}
	first, other, empty := create("matching", literal), create("matching", "other"), create("empty", "")
	unscoped := unscopedNetworkClient(t, instance.URL)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		payload := ""
		if method == http.MethodPut {
			payload = `{"security_group":{"description":"must not change"}}`
		}
		for _, denied := range []struct {
			token  string
			status int
		}{
			{"", http.StatusUnauthorized}, {"invalid-token", http.StatusUnauthorized},
			{second.Token(), http.StatusNotFound}, {unscoped.ProviderClient.Token(), http.StatusForbidden},
		} {
			status, _, body := request(t, instance, method, securityGroupsPath+"/"+first.ID, payload,
				map[string]string{"X-Auth-Token": denied.token})
			require.Equal(t, denied.status, status, "%s", body)
		}
	}
	retained, err := groups.Get(ctx, client, first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, first, retained)
	project := url.QueryEscape(first.ProjectID)
	for _, filter := range []struct {
		query string
		want  []string
	}{
		{"description=" + url.QueryEscape(literal), []string{first.ID}},
		{"description=" + url.QueryEscape("literal/+ description"), []string{}},
		{"description=" + url.QueryEscape("literal%2F  description"), []string{}},
		{"description=" + url.QueryEscape(strings.Repeat("한", 256)), []string{}},
		{"description=null", []string{}},
		{"description=" + url.QueryEscape(literal) + "&description=other", []string{first.ID, other.ID}},
		{"description=" + url.QueryEscape(literal) + "&description=other&name=matching&project_id=" + project, []string{first.ID, other.ID}},
		{"description=" + url.QueryEscape(literal) + "&project_id=other-project", []string{}},
		{"description=&name=empty", []string{empty.ID}},
		{"description=other&name=empty", []string{}},
		{"name=matching", []string{first.ID, other.ID}},
	} {
		status, headers, body := request(t, instance, http.MethodGet, securityGroupsPath+"?"+filter.query, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var listed struct {
			Groups []groups.SecGroup `json:"security_groups"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		require.NotNil(t, listed.Groups)
		var topLevel map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &topLevel))
		assert.Len(t, topLevel, 1)
		assert.NotContains(t, topLevel, "security_groups_links")
		ids := make([]string, len(listed.Groups))
		for i, group := range listed.Groups {
			ids[i] = group.ID
			if group.ID == first.ID {
				assert.Equal(t, *first, group)
			}
		}
		assert.ElementsMatch(t, filter.want, ids, "%s", filter.query)
	}
}
