package network

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func projectCredentials(projectID string, roles ...string) Credentials {
	return Credentials{UserID: "user", ProjectID: projectID, Roles: roles}
}

func TestPolicyRulesCompile(t *testing.T) {
	_, err := policy.NewEnforcer(policyRules)

	require.NoError(t, err)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/network.py
func TestNetworkPolicyRoles(t *testing.T) {
	own := policy.Target{"project_id": "p", "shared": false, "router:external": false}
	other := policy.Target{"project_id": "q", "shared": false, "router:external": false}
	tests := []struct {
		name        string
		action      string
		target      policy.Target
		credentials Credentials
		allowed     bool
	}{
		{"reader reads", "get_network", own, projectCredentials("p", "reader"), true},
		{"reader cannot create", "create_network", own, projectCredentials("p", "reader"), false},
		{"member creates", "create_network", own, projectCredentials("p", "member", "reader"), true},
		{"member cannot read another project", "get_network", other, projectCredentials("p", "member", "reader"), false},
		{"shared field grants reads", "get_network", policy.Target{"project_id": "q", "shared": true},
			projectCredentials("p", "reader"), true},
		{"external field grants reads", "get_network", policy.Target{"project_id": "q", "router:external": true},
			projectCredentials("p", "reader"), true},
		{"admin updates another project", "update_network", other, projectCredentials("admin", "admin"), true},
		{"service reads another project", "get_network", other, projectCredentials("s", "service"), true},
		{"unrelated role", "get_network", own, projectCredentials("p", "observer"), false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			allowed := Check(test.action, test.target, test.credentials)

			assert.Equal(t, test.allowed, allowed)
		})
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/policy.py#L200-L252
func TestPolicyAttributesComposeRule(t *testing.T) {
	member := projectCredentials("p", "member", "reader")
	target := policy.Target{"project_id": "p"}

	err := Enforce("create_network", []PolicyAttribute{{Name: "shared"}, {Name: "port_security_enabled"}},
		target, member)

	require.Error(t, err)
	assert.Equal(t,
		"((rule:create_network and rule:create_network:shared) and rule:create_network:port_security_enabled)"+
			" is disallowed by policy", err.Error())
	assert.NoError(t, Enforce("create_network", []PolicyAttribute{{Name: "shared"}}, target,
		projectCredentials("p", "admin")))
}

func TestPolicyAttributeKeysCompose(t *testing.T) {
	err := NewPolicyError("create_port", []PolicyAttribute{
		{Name: "fixed_ips", Keys: []string{"subnet_id", "ip_address"}}, {Name: "allowed_address_pairs", Keys: []string{}},
	})

	assert.Equal(t, "((rule:create_port and (rule:create_port:fixed_ips and "+
		"(rule:create_port:fixed_ips:subnet_id and rule:create_port:fixed_ips:ip_address))) and "+
		"rule:create_port:allowed_address_pairs) is disallowed by policy", err.Error())
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/port.py
func TestPortPolicyUsesNetworkOwnerAndDeviceOwner(t *testing.T) {
	member := projectCredentials("p", "member", "reader")
	onShared := policy.Target{"project_id": "p", "network:project_id": "q", NetworkSharedField: true}
	tests := []struct {
		name       string
		action     string
		attributes []PolicyAttribute
		target     policy.Target
		allowed    bool
	}{
		{"shared network port", "create_port", nil, onShared, true},
		{"shared network address", "create_port",
			[]PolicyAttribute{{Name: "fixed_ips", Keys: []string{"ip_address"}}}, onShared, false},
		{"private foreign network", "create_port", nil,
			policy.Target{"project_id": "p", "network:project_id": "q", NetworkSharedField: false}, false},
		{"own compute port", "delete_port", nil,
			policy.Target{"project_id": "p", "network:project_id": "p", "device_owner": "compute:nova"}, false},
		{"own router interface", "delete_port", nil,
			policy.Target{"project_id": "p", "network:project_id": "p", "device_owner": "network:router_interface"}, true},
		{"MAC needs manager", "update_port", []PolicyAttribute{{Name: "mac_address"}},
			policy.Target{"project_id": "p", "network:project_id": "p"}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := Enforce(test.action, test.attributes, test.target, member)

			assert.Equal(t, test.allowed, err == nil, "%v", err)
		})
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/rbac.py
func TestRBACPolicyWildcardRequiresAdmin(t *testing.T) {
	attributes := []PolicyAttribute{{Name: "object_type"}, {Name: "target_tenant"}, {Name: "action"}}
	wildcard := policy.Target{
		"project_id": "p", "target_tenant": "*", "target_project": "*", "action": "access_as_shared",
	}
	external := policy.Target{
		"project_id": "p", "target_tenant": "q", "target_project": "q", "action": "access_as_external",
	}
	targeted := policy.Target{
		"project_id": "p", "target_tenant": "q", "target_project": "q", "action": "access_as_shared",
	}
	member := projectCredentials("p", "member", "reader")

	assert.Error(t, Enforce("create_rbac_policy", attributes, wildcard, member))
	assert.Error(t, Enforce("create_rbac_policy", attributes, external, member))
	assert.NoError(t, Enforce("create_rbac_policy", attributes, targeted, member))
	assert.NoError(t, Enforce("create_rbac_policy", attributes, wildcard, projectCredentials("p", "admin")))
}

func TestGlobalAccessCoversAdminAndService(t *testing.T) {
	assert.True(t, HasGlobalAccess(projectCredentials("p", "admin")))
	assert.True(t, HasGlobalAccess(projectCredentials("p", "service")))
	assert.False(t, HasGlobalAccess(projectCredentials("p", "manager", "member", "reader")))
	assert.True(t, IsAdmin(projectCredentials("p", "admin")))
	assert.False(t, IsAdmin(projectCredentials("p", "service")))
}

func TestNetworkTargetReportsViewerSharing(t *testing.T) {
	service := New(seedNetworkForPolicy(), func() string { return "20000000-0000-4000-8000-000000000001" })
	_, err := service.CreateRBACPolicy("owner", RBACPolicyCreate{
		ObjectType: "network", ObjectID: policySeedNetworkID, TargetProject: "viewer", Action: "access_as_shared",
	})
	require.NoError(t, err)

	shared, found := service.NetworkTarget("viewer", policySeedNetworkID)
	private, _ := service.NetworkTarget("stranger", policySeedNetworkID)

	require.True(t, found)
	assert.Equal(t, "owner", TargetOwner(shared))
	assert.True(t, Check("get_network", shared, projectCredentials("viewer", "reader")))
	assert.False(t, Check("get_network", private, projectCredentials("stranger", "reader")))
}

const policySeedNetworkID = "10000000-0000-4000-8000-000000000001"

func seedNetworkForPolicy() domain.Network {
	return domain.Network{ID: policySeedNetworkID, ProjectID: "owner", Name: "private"}
}
