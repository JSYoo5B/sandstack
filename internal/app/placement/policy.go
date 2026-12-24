package placement

import (
	"errors"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

// Policy holds Placement's default rules with enforce_scope and
// enforce_new_defaults set, as they are by default.
type Policy struct{ enforcer *policy.Enforcer }

const (
	adminOrService       = "role:admin or role:service"
	readerAdminOrService = "role:admin or (role:reader and project_id:%(project_id)s) or role:service"
)

// ActionTotalUsages lets a reader see the usages of the token's own project.
const ActionTotalUsages = "placement:usages"

// https://github.com/openstack/placement/tree/0f8123b47fc6948164ada868907497d12da890fb/placement/policies
func NewPolicy() (*Policy, error) {
	rules := []policy.RuleDefault{
		{Name: ActionTotalUsages, Check: readerAdminOrService, ScopeTypes: []string{policy.ScopeProject}},
		{Name: "placement:reshaper:reshape", Check: "role:service", ScopeTypes: []string{policy.ScopeProject}},
	}
	for resource, operations := range map[string][]string{
		"resource_providers":             {"list", "create", "show", "update", "delete", "usages"},
		"resource_providers:inventories": {"list", "create", "show", "update", "delete"},
		"resource_providers:aggregates":  {"list", "update"},
		"resource_providers:traits":      {"list", "update", "delete"},
		"resource_providers:allocations": {"list"},
		"resource_classes":               {"list", "create", "show", "update", "delete"},
		"traits":                         {"list", "show", "update", "delete"},
		"allocations":                    {"list", "manage", "update", "delete"},
		"allocation_candidates":          {"list"},
	} {
		for _, operation := range operations {
			rules = append(rules, policy.RuleDefault{
				Name: "placement:" + resource + ":" + operation, Check: adminOrService,
				ScopeTypes: []string{policy.ScopeProject},
			})
		}
	}
	enforcer, err := policy.NewEnforcer(rules)
	if err != nil {
		return nil, err
	}
	return &Policy{enforcer: enforcer}, nil
}

// Refusal returns Placement's reason for refusing the action, or an empty
// string. projectID is the project whose usages the caller asks for, if any. A
// token of another scope is refused with the bare name of the action.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/policy.py#L83-L124
func (p *Policy) Refusal(action string, caller policy.Credentials, projectID *string) string {
	target := policy.Target{}
	if projectID != nil {
		target["project_id"] = *projectID
	}
	err := p.enforcer.Enforce(action, target, caller.Values())
	switch {
	case err == nil:
		return ""
	case errors.Is(err, policy.ErrInvalidScope):
		return action
	default:
		return "Policy does not allow " + action + " to be performed."
	}
}
