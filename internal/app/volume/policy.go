package volume

import (
	"errors"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

var ErrPolicyForbidden = errors.New("policy does not allow the action")

type PolicyError struct {
	Action string
}

func (e PolicyError) Error() string {
	return "Policy doesn't allow " + e.Action + " to be performed."
}

func (e PolicyError) Is(target error) bool {
	return target == ErrPolicyForbidden
}

type Credentials struct {
	UserID          string
	UserDomainID    string
	ProjectID       string
	ProjectDomainID string
	DomainID        string
	System          bool
	Roles           []string
}

type Policy struct {
	enforcer *policy.Enforcer
}

func NewPolicy() (*Policy, error) {
	enforcer, err := policy.NewEnforcer(policyRules)
	if err != nil {
		return nil, err
	}
	return &Policy{enforcer: enforcer}, nil
}

func (p *Policy) IsAdmin(credentials Credentials) bool {
	values := credentials.contextValues()
	return p.enforcer.Allowed(contextIsAdminRule, policy.Target(values), values)
}

func (p *Policy) Authorize(credentials Credentials, action, projectID string) error {
	target := policy.Target{"project_id": projectID, "user_id": credentials.UserID}
	if !p.enforcer.Allowed(action, target, p.values(credentials)) {
		return PolicyError{Action: action}
	}
	return nil
}

func (p *Policy) values(credentials Credentials) map[string]any {
	values := credentials.contextValues()
	values["is_admin"] = p.IsAdmin(credentials)
	return values
}

func (c Credentials) contextValues() map[string]any {
	scoped := policy.Credentials{
		UserID:          c.UserID,
		UserDomainID:    c.UserDomainID,
		ProjectID:       c.ProjectID,
		ProjectDomainID: c.ProjectDomainID,
		DomainID:        c.DomainID,
		Roles:           c.Roles,
		Extra:           map[string]any{"is_admin_project": true},
	}
	if c.System {
		scoped.SystemScope = "all"
	}
	return scoped.Values()
}
