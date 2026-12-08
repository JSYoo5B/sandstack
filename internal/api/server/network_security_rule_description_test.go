package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/standardattrdescription.py#L22-L27
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
func TestGophercloudManagesSecurityRuleDescriptionsWithoutChangingBindings(t *testing.T) {
	instance := startServer(t, "")
	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	client, ctx := resources.service, t.Context()
	group, err := groups.Create(ctx, client, groups.CreateOpts{Name: "described rules"}).Extract()
	require.NoError(t, err)
	require.Len(t, group.Rules, 2)
	bound := []string{group.ID}
	port, err := ports.Create(ctx, client, ports.CreateOpts{NetworkID: resources.networkID, SecurityGroups: &bound}).Extract()
	require.NoError(t, err)
	const literal = "설명%2F+ rule\n "
	opts := rules.CreateOpts{
		SecGroupID: group.ID, Direction: rules.DirIngress, EtherType: rules.EtherType4,
		Protocol: rules.ProtocolTCP, PortRangeMin: 22, PortRangeMax: 22,
		RemoteIPPrefix: "192.0.2.7/24", Description: literal,
	}
	single, err := rules.Create(ctx, client, opts).Extract()
	require.NoError(t, err)
	bulkOpts := opts
	bulkOpts.PortRangeMin, bulkOpts.PortRangeMax = 443, 443
	bulk, err := rules.CreateBulk(ctx, client, []rules.CreateOpts{bulkOpts}).Extract()
	require.NoError(t, err)
	require.Len(t, bulk, 1)
	read, err := rules.Get(ctx, client, single.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, single, read)
	assert.Equal(t, literal, read.Description)
	list := func() []rules.SecGroupRule {
		t.Helper()
		pages, err := rules.List(client, rules.ListOpts{Description: literal, SecGroupID: group.ID}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := rules.ExtractRules(pages)
		require.NoError(t, err)
		return listed
	}

	assert.ElementsMatch(t, []rules.SecGroupRule{*single, bulk[0]}, list())

	current, err := groups.Get(ctx, client, group.ID).Extract()
	require.NoError(t, err)
	assert.ElementsMatch(t, append(append([]rules.SecGroupRule{}, group.Rules...), *single, bulk[0]), current.Rules)
	duplicate := opts
	duplicate.Description = "different description"
	_, err = rules.Create(ctx, client, duplicate).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	unchanged, err := groups.Get(ctx, client, group.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, current, unchanged)
	for _, rule := range []rules.SecGroupRule{*single, bulk[0]} {
		read, err := rules.Get(ctx, client, rule.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &rule, read)
		require.NoError(t, rules.Delete(ctx, client, rule.ID).ExtractErr())
	}
	assert.Empty(t, list())
	remaining, err := groups.Get(ctx, client, group.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, withoutRevisionState(group), withoutRevisionState(remaining))
	recreateStarted := time.Now().UTC()
	recreated, err := rules.Create(ctx, client, opts).Extract()
	recreateFinished := time.Now().UTC()
	require.NoError(t, err)
	assert.NotEqual(t, single.ID, recreated.ID)
	assert.WithinRange(t, recreated.CreatedAt, recreateStarted.Truncate(time.Second), recreateFinished)
	assert.Equal(t, recreated.CreatedAt, recreated.UpdatedAt)
	assert.Zero(t, recreated.RevisionNumber)
	want := *single
	want.ID = recreated.ID
	want.CreatedAt, want.UpdatedAt = recreated.CreatedAt, recreated.UpdatedAt
	assert.Equal(t, &want, recreated)
	currentPort, err := ports.Get(ctx, client, port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, port, currentPort)
}

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/api_common.py#L77-L145
// Empty-description filtering is SandStack's supported empty-string subset.
func TestNeutronSecurityRuleDescriptionFiltersAndAccess(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client, ctx := newBootClients(t, instance).network, t.Context()
	group, err := groups.Create(ctx, client, groups.CreateOpts{Name: "description filters"}).Extract()
	require.NoError(t, err)
	otherGroup, err := groups.Create(ctx, client, groups.CreateOpts{Name: "other filters"}).Extract()
	require.NoError(t, err)
	const literal = "literal%2F+ description"
	create := func(groupID, description string, port int) *rules.SecGroupRule {
		t.Helper()
		rule, err := rules.Create(ctx, client, rules.CreateOpts{
			SecGroupID: groupID, Direction: rules.DirIngress, EtherType: rules.EtherType4,
			Protocol: rules.ProtocolTCP, PortRangeMin: port, PortRangeMax: port, Description: description,
		}).Extract()
		require.NoError(t, err)
		return rule
	}
	first, other, empty := create(group.ID, literal, 22), create(group.ID, "other", 443), create(group.ID, "", 80)
	elsewhere := create(otherGroup.ID, literal, 22)
	unscoped := unscopedNetworkClient(t, instance.URL)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		for _, denied := range []struct {
			token  string
			status int
		}{
			{"", http.StatusUnauthorized}, {"invalid-token", http.StatusUnauthorized},
			{second.Token(), http.StatusNotFound}, {unscoped.ProviderClient.Token(), http.StatusForbidden},
		} {
			status, _, body := request(t, instance, method, securityGroupRulesPath+"/"+first.ID, "",
				map[string]string{"X-Auth-Token": denied.token})
			require.Equal(t, denied.status, status, "%s", body)
		}
	}
	for _, denied := range []struct {
		token  string
		status int
	}{
		{"", http.StatusUnauthorized}, {"invalid-token", http.StatusUnauthorized},
		{second.Token(), http.StatusForbidden}, {unscoped.ProviderClient.Token(), http.StatusForbidden},
	} {
		payload := fmt.Sprintf(`{"security_group_rule":{"security_group_id":%q,"direction":"ingress",`+
			`"ethertype":"IPv4","description":"must not create"}}`, group.ID)
		status, _, body := request(t, instance, http.MethodPost, securityGroupRulesPath, payload,
			map[string]string{"X-Auth-Token": denied.token})
		require.Equal(t, denied.status, status, "%s", body)
	}
	retained, err := rules.Get(ctx, client, first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, first, retained)
	for _, denied := range []struct {
		token  string
		status int
	}{
		{"", http.StatusUnauthorized}, {"invalid-token", http.StatusUnauthorized},
		{unscoped.ProviderClient.Token(), http.StatusForbidden},
	} {
		status, _, body := request(t, instance, http.MethodGet, securityGroupRulesPath+"?description="+url.QueryEscape(literal), "",
			map[string]string{"X-Auth-Token": denied.token})
		require.Equal(t, denied.status, status, "%s", body)
	}
	project := url.QueryEscape(first.ProjectID)
	for _, filter := range []struct {
		query string
		want  []string
	}{
		{"description=" + url.QueryEscape(literal), []string{first.ID, elsewhere.ID}},
		{"description=" + url.QueryEscape("literal/+ description"), []string{}},
		{"description=" + url.QueryEscape("literal%2F  description"), []string{}},
		{"description=" + url.QueryEscape(strings.Repeat("한", 256)), []string{}},
		{"description=null", []string{}},
		{"description=" + url.QueryEscape(literal) + "&description=other", []string{first.ID, other.ID, elsewhere.ID}},
		{"description=" + url.QueryEscape(literal) + "&description=other&security_group_id=" + group.ID + "&direction=ingress&project_id=" + project, []string{first.ID, other.ID}},
		{"description=" + url.QueryEscape(literal) + "&direction=egress", []string{}},
		{"description=" + url.QueryEscape(literal) + "&project_id=other-project", []string{}},
		{"description=&security_group_id=" + group.ID + "&direction=ingress", []string{empty.ID}},
		{"security_group_id=" + group.ID + "&direction=ingress", []string{first.ID, other.ID, empty.ID}},
	} {
		status, headers, body := request(t, instance, http.MethodGet, securityGroupRulesPath+"?"+filter.query, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var listed struct {
			Rules []rules.SecGroupRule `json:"security_group_rules"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		require.NotNil(t, listed.Rules)
		var topLevel map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &topLevel))
		assert.Len(t, topLevel, 1)
		ids := make([]string, len(listed.Rules))
		for i, rule := range listed.Rules {
			ids[i] = rule.ID
			if rule.ID == first.ID {
				assert.Equal(t, *first, rule)
			}
		}
		assert.ElementsMatch(t, filter.want, ids, "%s", filter.query)
	}
	status, _, body := request(t, instance, http.MethodGet,
		securityGroupRulesPath+"?description="+url.QueryEscape(literal), "", map[string]string{"X-Auth-Token": second.Token()})
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"security_group_rules":[]}`, string(body))
}

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/validators/__init__.py#L318-L337
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/attributes.py#L208-L237
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/v2/base.py#L711-L775
func TestNeutronSecurityRuleDescriptionValidationIsAtomic(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	client, ctx := resources.service, t.Context()
	group, err := groups.Create(ctx, client, groups.CreateOpts{Name: "atomic descriptions"}).Extract()
	require.NoError(t, err)
	bound := []string{group.ID}
	_, err = ports.Create(ctx, client, ports.CreateOpts{NetworkID: resources.networkID, SecurityGroups: &bound}).Extract()
	require.NoError(t, err)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	ruleBody := func(port int, description string) string {
		return fmt.Sprintf(`{"security_group_id":%q,"direction":"ingress","ethertype":"IPv4","protocol":"tcp",`+
			`"port_range_min":%d,"port_range_max":%d,"description":%s}`, group.ID, port, port, description)
	}
	readState := func() [3]string {
		t.Helper()
		var state [3]string
		for i, path := range []string{securityGroupsPath, securityGroupRulesPath, portsPath} {
			status, _, body := request(t, instance, http.MethodGet, path, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			state[i] = string(body)
		}
		return state
	}
	baseline := readState()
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
			valid := ruleBody(2200, `"first%2F+"`)
			bad := ruleBody(2201, invalid.value)
			for _, payload := range []string{
				`{"security_group_rule":` + bad + `}`,
				`{"security_group_rules":[` + valid + `,` + bad + `]}`,
				`{"security_group_rules":[{"security_group_rule":` + valid + `},{"security_group_rule":` + bad + `}]}`,
			} {
				status, headers, body := request(t, instance, http.MethodPost, securityGroupRulesPath, payload, auth)
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
				requireJSON(t, headers)
				assert.JSONEq(t, expected, string(body))
				for i, current := range readState() {
					assert.JSONEq(t, withoutRevisionJSON(t, baseline[i]), withoutRevisionJSON(t, current))
				}
			}
			for _, wrapped := range []bool{false, true} {
				first, second := valid, ruleBody(2201, `"second%2F+"`)
				if wrapped {
					first, second = `{"security_group_rule":`+first+`}`, `{"security_group_rule":`+second+`}`
				}
				status, headers, body := request(t, instance, http.MethodPost, securityGroupRulesPath,
					`{"security_group_rules":[`+first+`,`+second+`]}`, auth)
				require.Equal(t, http.StatusCreated, status, "%s", body)
				requireJSON(t, headers)
				var response struct {
					Rules []rules.SecGroupRule `json:"security_group_rules"`
				}
				require.NoError(t, json.Unmarshal(body, &response))
				require.Len(t, response.Rules, 2)
				assert.Equal(t, "first%2F+", response.Rules[0].Description)
				assert.Equal(t, "second%2F+", response.Rules[1].Description)
				for _, rule := range response.Rules {
					require.NoError(t, rules.Delete(ctx, client, rule.ID).ExtractErr())
				}
				for i, current := range readState() {
					assert.JSONEq(t, withoutRevisionJSON(t, baseline[i]), withoutRevisionJSON(t, current))
				}
			}
		})
	}
	for i, description := range []string{"", strings.Repeat("한", 255), strings.Repeat("e\u0301", 127) + " ", " \t설명%2F+\n "} {
		payload := ruleBody(2300+i, fmt.Sprintf("%q", description))
		if description == "" {
			payload = strings.Replace(payload, `,"description":""`, "", 1)
		}
		status, headers, body := request(t, instance, http.MethodPost, securityGroupRulesPath,
			`{"security_group_rule":`+payload+`}`, auth)
		require.Equal(t, http.StatusCreated, status, "%s", body)
		requireJSON(t, headers)
		var response struct {
			Rule map[string]json.RawMessage `json:"security_group_rule"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		require.Contains(t, response.Rule, "description")
		assert.JSONEq(t, fmt.Sprintf("%q", description), string(response.Rule["description"]))
	}
}
