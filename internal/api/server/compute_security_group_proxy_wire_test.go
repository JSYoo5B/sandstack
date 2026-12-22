package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/secgroups"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/security_groups.py
func TestNovaSecurityGroupProxyManagesGroupsAndRules(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	call := func(method, path, content string, want int) string {
		t.Helper()
		status, _, body := computeCall(t, instance, member, method, path, content)
		require.Equal(t, want, status, "%s %s: %s", method, path, body)
		return string(body)
	}
	identifier := func(body, envelope string) string {
		t.Helper()
		var decoded map[string]struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &decoded))
		require.NotEmpty(t, decoded[envelope].ID)
		return decoded[envelope].ID
	}

	group := identifier(call(http.MethodPost, "/os-security-groups",
		`{"security_group":{"name":"web","description":"d"}}`, http.StatusOK), "security_group")
	path := "/os-security-groups/" + group
	assert.Contains(t, call(http.MethodPut, path,
		`{"security_group":{"name":"front","description":"e"}}`, http.StatusOK), `"name":"front"`)
	assert.Contains(t, call(http.MethodGet, "/os-security-groups", "", http.StatusOK), `"name":"front"`)
	assert.NotContains(t, call(http.MethodGet, "/os-security-groups?offset=9", "", http.StatusOK), `"name"`)

	content := `{"security_group_rule":{"parent_group_id":"` + group +
		`","ip_protocol":"tcp","from_port":"22","to_port":22}}`
	created := call(http.MethodPost, "/os-security-group-rules", content, http.StatusOK)
	rule := identifier(created, "security_group_rule")
	assert.Contains(t, created, `"ip_range":{"cidr":"0.0.0.0/0"}`)
	assert.Contains(t, call(http.MethodPost, "/os-security-group-rules", content, http.StatusBadRequest),
		"This rule already exists in group "+group)
	remote := call(http.MethodPost, "/os-security-group-rules",
		`{"security_group_rule":{"parent_group_id":"`+group+`","group_id":"`+group+`","ip_protocol":"icmp"}}`,
		http.StatusOK)
	assert.Contains(t, remote, `"name":"front"`)
	assert.Contains(t, remote, `"from_port":-1`)
	for body, fault := range map[string]string{
		`"ip_protocol":"tcp"`:                                      "Not enough parameters to build a valid rule.",
		`"ip_protocol":"gre","from_port":1,"to_port":2`:            "Invalid IP protocol gre.",
		`"ip_protocol":"tcp","from_port":3,"to_port":2`:            "Former value cannot be greater",
		`"ip_protocol":"tcp","from_port":1,"to_port":2,"cidr":"x"`: "x is not a valid IP network.",
	} {
		assert.Contains(t, call(http.MethodPost, "/os-security-group-rules",
			`{"security_group_rule":{"parent_group_id":"`+group+`",`+body+`}}`, http.StatusBadRequest), fault)
	}
	call(http.MethodDelete, "/os-security-group-rules/"+rule, "", http.StatusAccepted)
	call(http.MethodDelete, "/os-security-group-rules/"+rule, "", http.StatusNotFound)

	call(http.MethodGet, "/os-security-groups/abc", "", http.StatusBadRequest)
	call(http.MethodPost, "/os-security-groups", `{"security_group":{"name":"x"}}`, http.StatusBadRequest)
	call(http.MethodPost, "/os-security-groups",
		`{"security_group":{"name":"default","description":""}}`, http.StatusForbidden)
	call(http.MethodDelete, "/os-security-groups/9e19d5b5-73f3-41c2-bcd5-d7e6c83d6d2d", "", http.StatusBadRequest)
	call(http.MethodDelete, path, "", http.StatusAccepted)
	call(http.MethodGet, path, "", http.StatusNotFound)
}

func TestNovaSecurityGroupProxyIsRemovedAt236(t *testing.T) {
	call := hostAdminCall(t)

	status, body := call(http.MethodGet, "/os-security-groups", "2.36", "")

	assert.Equal(t, http.StatusNotFound, status, "%s", body)
}

func TestNovaSecurityGroupProxyServesGophercloud(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewComputeV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)

	group, err := secgroups.Create(t.Context(), client,
		secgroups.CreateOpts{Name: "web", Description: "d"}).Extract()
	require.NoError(t, err)
	rule, err := secgroups.CreateRule(t.Context(), client, secgroups.CreateRuleOpts{
		ParentGroupID: group.ID, IPProtocol: "tcp", FromPort: 80, ToPort: 80, CIDR: "10.0.0.0/8",
	}).Extract()
	require.NoError(t, err)
	stored, err := secgroups.Get(t.Context(), client, group.ID).Extract()
	require.NoError(t, err)

	require.Len(t, stored.Rules, 1)
	assert.Equal(t, rule.ID, stored.Rules[0].ID)
	assert.Equal(t, "10.0.0.0/8", stored.Rules[0].IPRange.CIDR)
	require.NoError(t, secgroups.DeleteRule(t.Context(), client, rule.ID).ExtractErr())
	require.NoError(t, secgroups.Delete(t.Context(), client, group.ID).ExtractErr())
}
