package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const defaultRulesPath = "/network/v2.0/default-security-group-rules"

type defaultRuleWire struct {
	ID               string  `json:"id"`
	Direction        string  `json:"direction"`
	Protocol         *string `json:"protocol"`
	RemoteGroupID    *string `json:"remote_group_id"`
	UsedInDefault    bool    `json:"used_in_default_sg"`
	UsedInNonDefault bool    `json:"used_in_non_default_sg"`
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/securitygroups_db.py#L557-L700
func TestDefaultSecurityGroupRulesShapeNewGroups(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": issueAdminToken(t, instance, "").ID}
	list := func() []defaultRuleWire {
		t.Helper()
		status, _, data := request(t, instance, http.MethodGet, defaultRulesPath, "", auth)
		require.Equal(t, http.StatusOK, status)
		var body struct {
			Rules []defaultRuleWire `json:"default_security_group_rules"`
		}
		require.NoError(t, json.Unmarshal(data, &body))
		return body.Rules
	}
	seeded := list()
	require.Len(t, seeded, 4)

	status, _, data := request(t, instance, http.MethodPost, defaultRulesPath,
		`{"default_security_group_rule":{"direction":"ingress","protocol":"tcp","port_range_min":22,`+
			`"port_range_max":22,"used_in_default_sg":false,"used_in_non_default_sg":true}}`, auth)
	require.Equal(t, http.StatusCreated, status)
	var created struct {
		Rule defaultRuleWire `json:"default_security_group_rule"`
	}
	require.NoError(t, json.Unmarshal(data, &created))

	status, _, group := request(t, instance, http.MethodPost, "/network/v2.0/security-groups",
		`{"security_group":{"name":"templated"}}`, auth)
	require.Equal(t, http.StatusCreated, status)
	status, _, _ = request(t, instance, http.MethodDelete, defaultRulesPath+"/"+created.Rule.ID, "", auth)

	assert.Equal(t, http.StatusNoContent, status)
	assert.Contains(t, string(group), `"port_range_min":22`)
	assert.Len(t, list(), 4)
}

func TestDefaultSecurityGroupRuleRefusals(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": issueAdminToken(t, instance, "").ID}

	for _, test := range []struct {
		name, method, path, body, kind, message string
		status                                  int
	}{
		{
			name: "missing flag", method: http.MethodPost, path: defaultRulesPath,
			body:   `{"default_security_group_rule":{"direction":"egress"}}`,
			status: http.StatusBadRequest, kind: "HTTPBadRequest",
			message: "Failed to parse request. Required attribute 'used_in_default_sg' not specified",
		},
		{
			name: "duplicate", method: http.MethodPost, path: defaultRulesPath,
			body: `{"default_security_group_rule":{"direction":"egress",` +
				`"used_in_default_sg":true,"used_in_non_default_sg":true}}`,
			status: http.StatusConflict, kind: "DefaultSecurityGroupRuleExists",
			message: "Default Security group rule already exists. Rule id is ",
		},
		{
			name: "bulk", method: http.MethodPost, path: defaultRulesPath,
			body:   `{"default_security_group_rules":[]}`,
			status: http.StatusBadRequest, kind: "HTTPBadRequest", message: "Bulk operation not supported",
		},
		{
			name: "unknown rule", method: http.MethodDelete, path: defaultRulesPath + "/missing",
			status: http.StatusNotFound, kind: "DefaultSecurityGroupRuleNotFound",
			message: "Default Security Group rule missing does not exist",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, data := request(t, instance, test.method, test.path, test.body, auth)

			assert.Equal(t, test.status, status)
			assert.Contains(t, string(data), `"type":"`+test.kind+`"`)
			assert.Contains(t, string(data), test.message)
		})
	}
}
