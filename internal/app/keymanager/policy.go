package keymanager

import (
	"slices"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
)

// Policy holds Barbican's default rules with enforce_scope and
// enforce_new_defaults set, as they are by default.
type Policy struct{ enforcer *policy.Enforcer }

const newDefaults = "True:%(enforce_new_defaults)s and "

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/common/policies/base.py#L21-L74
var baseRules = []policy.RuleDefault{
	{Name: "secret_project_match", Check: "project_id:%(target.secret.project_id)s"},
	{Name: "secret_project_member", Check: "role:member and rule:secret_project_match"},
	{Name: "secret_project_admin", Check: "role:admin and rule:secret_project_match"},
	{Name: "secret_owner", Check: "user_id:%(target.secret.creator_id)s"},
	{Name: "secret_is_not_private", Check: "True:%(target.secret.read_project_access)s"},
	{Name: "secret_acl_read", Check: "'read':%(target.secret.read)s"},
	{Name: "container_project_match", Check: "project_id:%(target.container.project_id)s"},
	{Name: "container_project_member", Check: "role:member and rule:container_project_match"},
	{Name: "container_project_admin", Check: "role:admin and rule:container_project_match"},
	{Name: "container_owner", Check: "user_id:%(target.container.creator_id)s"},
	{Name: "container_is_not_private", Check: "True:%(target.container.read_project_access)s"},
	{Name: "container_acl_read", Check: "'read':%(target.container.read)s"},
	{Name: "order_project_match", Check: "project_id:%(target.order.project_id)s"},
	{Name: "order_project_member", Check: "role:member and rule:order_project_match"},
}

const (
	secretAccess = "rule:secret_project_admin or " +
		"(rule:secret_project_member and rule:secret_owner) or " +
		"(rule:secret_project_member and rule:secret_is_not_private)"
	containerAccess = "rule:container_project_admin or " +
		"(rule:container_project_member and rule:container_owner) or " +
		"(rule:container_project_member and rule:container_is_not_private)"
)

// https://github.com/openstack/barbican/tree/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/common/policies
func actions(check string, names ...string) []policy.RuleDefault {
	rules := make([]policy.RuleDefault, len(names))
	for i, name := range names {
		rules[i] = policy.RuleDefault{
			Name: name, Check: newDefaults + "(" + check + ")", ScopeTypes: []string{policy.ScopeProject},
		}
	}
	return rules
}

func NewPolicy() (*Policy, error) {
	enforcer, err := policy.NewEnforcer(slices.Concat(baseRules,
		actions("role:member",
			"secrets:post", "secrets:get", "containers:post", "containers:get",
			"orders:post", "orders:get", "orders:put"),
		actions("role:admin or "+secretAccess+" or rule:secret_acl_read", "secret:get"),
		actions("role:admin or "+secretAccess, "secret:delete"),
		actions(secretAccess,
			"secret:put", "secret_meta:post", "secret_meta:put", "secret_meta:delete",
			"secret_acls:get", "secret_acls:put_patch", "secret_acls:delete"),
		actions(secretAccess+" or rule:secret_acl_read",
			"secret:decrypt", "secret_meta:get",
			"secret_consumers:get", "secret_consumers:post", "secret_consumers:delete"),
		actions(containerAccess,
			"container:delete", "container_secret:post", "container_secret:delete",
			"container_acls:get", "container_acls:put_patch", "container_acls:delete"),
		actions(containerAccess+" or rule:container_acl_read",
			"container:get",
			"container_consumers:get", "container_consumers:post", "container_consumers:delete"),
		actions("role:admin or (rule:container_project_member and rule:container_owner) or "+
			"(rule:container_project_member and rule:container_is_not_private) or rule:container_acl_read",
			"consumer:get"),
		actions("rule:order_project_member", "order:get", "order:delete"),
		actions("role:reader", "quotas:get", "transport_keys:get", "transport_key:get",
			"secretstores:get", "secretstores:get_global_default", "secretstores:get_preferred"),
		// Members may also migrate a secret to their preferred store, which
		// needs more than the default single store.
		actions("role:admin", "project_quotas:get", "project_quotas:put", "project_quotas:delete",
			"transport_keys:post", "transport_key:delete", "secret:migrate_secretstore"),
	))
	if err != nil {
		return nil, err
	}
	return &Policy{enforcer: enforcer}, nil
}

// Allows checks an action that has no target resource.
func (p *Policy) Allows(action string, caller policy.Credentials) bool {
	return p.allows(action, caller, nil)
}

func (p *Policy) AllowsSecret(action string, caller policy.Credentials, secret domain.Secret) bool {
	return p.allows(action, caller, map[string]any{
		"secret": aclTarget(caller, secret.ProjectID, secret.CreatorID, secret.ACL),
	})
}

func (p *Policy) AllowsContainer(action string, caller policy.Credentials, container domain.Container) bool {
	return p.allows(action, caller, map[string]any{
		"container": aclTarget(caller, container.ProjectID, container.CreatorID, container.ACL),
	})
}

func (p *Policy) AllowsOrder(action string, caller policy.Credentials, order domain.Order) bool {
	return p.allows(action, caller, map[string]any{
		"order": map[string]any{"project_id": order.ProjectID, "creator_id": order.CreatorID},
	})
}

func (p *Policy) allows(action string, caller policy.Credentials, target map[string]any) bool {
	nested := map[string]any{"enforce_new_defaults": true}
	if target != nil {
		nested["target"] = target
	}
	return p.enforcer.Allowed(action, policy.FlattenTarget(nested), caller.Values())
}

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/controllers/__init__.py#L211-L285
func aclTarget(caller policy.Credentials, projectID, creatorID string, acl *domain.ACL) map[string]any {
	target := map[string]any{"project_id": projectID, "creator_id": creatorID, "read_project_access": true}
	if acl != nil {
		target["read_project_access"] = acl.ProjectAccess
		if slices.Contains(acl.Users, caller.UserID) {
			target["read"] = "read"
		}
	}
	return target
}
