package compute

import (
	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

const adminRule = "context_is_admin"

type PolicyError struct {
	Action string
}

func (e *PolicyError) Error() string {
	return "Policy doesn't allow " + e.Action + " to be performed."
}

type Credentials struct {
	UserID    string
	ProjectID string
	DomainID  string
	System    bool
	Roles     []string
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
	return p.enforcer.Allowed(adminRule, defaultTarget(credentials), baseValues(credentials))
}

func (p *Policy) Authorize(action string, credentials Credentials, target policy.Target) error {
	if target == nil {
		target = defaultTarget(credentials)
	}
	values := baseValues(credentials)
	values["is_admin"] = p.IsAdmin(credentials)
	if err := p.enforcer.Enforce(action, target, values); err != nil {
		return &PolicyError{Action: action}
	}
	return nil
}

func defaultTarget(credentials Credentials) policy.Target {
	return policy.Target{"project_id": credentials.ProjectID, "user_id": credentials.UserID}
}

func baseValues(credentials Credentials) map[string]any {
	values := policy.Credentials{
		UserID:    credentials.UserID,
		ProjectID: credentials.ProjectID,
		DomainID:  credentials.DomainID,
		Roles:     credentials.Roles,
	}
	if credentials.System {
		values.SystemScope = "all"
	}
	return values.Values()
}
