package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func defaultSecurityGroupIDs(t *testing.T, instance *httptest.Server, projectID, token string) []string {
	t.Helper()
	status, body := networkPolicySend(t, instance, http.MethodGet,
		securityGroupsPath+"?name=default&project_id="+projectID, "", token)
	require.Equal(t, http.StatusOK, status, "%s", body)
	return listedIDs(t, body, "security_groups")
}

// Neutron checks the bound ports first and lets an administrator delete an
// unused default group, which the next listing creates again.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/securitygroups_db.py#L266-L305
func TestAdministratorDeletesUnusedDefaultSecurityGroupWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	token, projectID := provider.Token(), tokenProjectID(t, provider)
	admin := issueAdminToken(t, instance, "").ID
	groups := defaultSecurityGroupIDs(t, instance, projectID, token)
	require.Len(t, groups, 1)
	path := securityGroupsPath + "/" + groups[0]
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, token)
	portID := createPolicyNetworkResource(t, instance, portsPath,
		fmt.Sprintf(`{"port":{"network_id":%q}}`, networkID), token)

	for _, caller := range []string{token, admin} {
		status, body := networkPolicySend(t, instance, http.MethodDelete, path, "", caller)
		assert.Equal(t, http.StatusConflict, status, "%s", body)
		assert.JSONEq(t, neutronError("SecurityGroupInUse", "Security Group "+groups[0]+" in use."), string(body))
	}
	status, body := networkPolicySend(t, instance, http.MethodDelete, portsPath+"/"+portID, "", token)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, body = networkPolicySend(t, instance, http.MethodDelete, path, "", token)
	assert.Equal(t, http.StatusConflict, status, "%s", body)
	assert.JSONEq(t, neutronError("SecurityGroupCannotRemoveDefault",
		"Insufficient rights for removing default security group."), string(body))

	status, body = networkPolicySend(t, instance, http.MethodDelete, path, "", admin)

	require.Equal(t, http.StatusNoContent, status, "%s", body)
	recreated := defaultSecurityGroupIDs(t, instance, projectID, token)
	require.Len(t, recreated, 1)
	assert.NotEqual(t, groups, recreated)
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/securitygroup.py#L68-L75
func TestSecurityGroupModeChangeInUseMessageWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	groupID := createPolicyNetworkResource(t, instance, securityGroupsPath, `{"security_group":{"name":"web"}}`, token)
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, token)
	createPolicyNetworkResource(t, instance, portsPath, fmt.Sprintf(
		`{"port":{"network_id":%q,"security_groups":[%q]}}`, networkID, groupID), token)

	status, body := networkPolicySend(t, instance, http.MethodPut, securityGroupsPath+"/"+groupID,
		`{"security_group":{"stateful":false}}`, token)

	assert.Equal(t, http.StatusConflict, status, "%s", body)
	assert.JSONEq(t, neutronError("SecurityGroupInUse", "Security Group "+groupID+" in use."), string(body))
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/securitygroups_db.py#L166-L189
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/securitygroups_db.py#L1055-L1068
func TestAdministratorListingCreatesDefaultGroupOfFilteredProjectWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID

	assert.Empty(t, defaultSecurityGroupIDs(t, instance, "first", token))
	assert.Len(t, defaultSecurityGroupIDs(t, instance, "first", admin), 1)
	for _, filter := range []string{"project_id=second", "tenant_id=third"} {
		status, body := networkPolicySend(t, instance, http.MethodGet,
			"/network/v2.0/security-group-rules?"+filter, "", admin)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var listed struct {
			Rules []json.RawMessage `json:"security_group_rules"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		assert.Len(t, listed.Rules, 4, filter)
	}
}
