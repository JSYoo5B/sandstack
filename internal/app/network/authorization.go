package network

import (
	"regexp"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

const (
	adminRule          = "context_is_admin"
	serviceRule        = "service_api"
	defaultRule        = "default"
	fieldCheckKind     = "field"
	NetworkSharedField = "network:shared"
)

var (
	enforcer    = newEnforcer()
	fieldChecks = collectFieldChecks()
)

func newEnforcer() *policy.Enforcer {
	enforcer, err := policy.NewEnforcer(policyRules)
	if err != nil {
		panic(err)
	}
	return enforcer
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

type PolicyAttribute struct {
	Name string
	Keys []string
}

type PolicyError struct {
	Rule string
}

func (e *PolicyError) Error() string {
	return e.Rule + " is disallowed by policy"
}

func (c Credentials) values(target policy.Target) map[string]any {
	credentials := policy.Credentials{
		UserID:          c.UserID,
		UserDomainID:    c.UserDomainID,
		ProjectID:       c.ProjectID,
		ProjectDomainID: c.ProjectDomainID,
		DomainID:        c.DomainID,
		Roles:           c.Roles,
		Extra:           map[string]any{fieldCheckKind: fieldFacts(target)},
	}
	if c.System {
		credentials.SystemScope = "all"
	}
	return credentials.Values()
}

func IsAdmin(credentials Credentials) bool {
	return enforcer.Allowed(adminRule, policy.Target{}, credentials.values(nil))
}

func HasGlobalAccess(credentials Credentials) bool {
	values := credentials.values(nil)
	return enforcer.Allowed(adminRule, policy.Target{}, values) ||
		enforcer.Allowed(serviceRule, policy.Target{}, values)
}

func Check(action string, target policy.Target, credentials Credentials) bool {
	return Enforce(action, nil, target, credentials) == nil
}

func Enforce(action string, attributes []PolicyAttribute, target policy.Target, credentials Credentials) error {
	values := credentials.values(target)
	allowed := allowedRule(action, target, values)
	for _, attribute := range attributes {
		name := action + ":" + attribute.Name
		allowed = allowedRule(name, target, values) && allowed
		for _, key := range attribute.Keys {
			allowed = allowedRule(name+":"+key, target, values) && allowed
		}
	}
	if !allowed {
		return NewPolicyError(action, attributes)
	}
	return nil
}

func NewPolicyError(action string, attributes []PolicyAttribute) *PolicyError {
	return &PolicyError{Rule: policyRule(action, attributes)}
}

func allowedRule(name string, target policy.Target, values map[string]any) bool {
	if _, registered := enforcer.Rule(name); !registered {
		name = defaultRule
	}
	return enforcer.Allowed(name, target, values)
}

func policyRule(action string, attributes []PolicyAttribute) string {
	rule := "rule:" + action
	for _, attribute := range attributes {
		attributeRule := "rule:" + action + ":" + attribute.Name
		if len(attribute.Keys) > 0 {
			subrules := make([]string, len(attribute.Keys))
			for i, key := range attribute.Keys {
				subrules[i] = attributeRule + ":" + key
			}
			attributeRule = "(" + attributeRule + " and (" + strings.Join(subrules, " and ") + "))"
		}
		rule = "(" + rule + " and " + attributeRule + ")"
	}
	return rule
}

type fieldCheck struct {
	match    string
	resource string
	field    string
	value    string
	pattern  *regexp.Regexp
}

var fieldCheckPattern = regexp.MustCompile(`field:([^\s()]+)`)

func collectFieldChecks() []fieldCheck {
	var checks []fieldCheck
	seen := map[string]bool{}
	for _, rule := range policyRules {
		for _, match := range fieldCheckPattern.FindAllStringSubmatch(rule.Check, -1) {
			if seen[match[1]] {
				continue
			}
			seen[match[1]] = true
			resource, fieldValue, _ := strings.Cut(match[1], ":")
			field, value, _ := strings.Cut(fieldValue, "=")
			check := fieldCheck{match: match[1], resource: resource, field: field, value: value}
			if pattern, found := strings.CutPrefix(value, "~"); found {
				check.pattern = regexp.MustCompile("^(?:" + pattern + ")")
			}
			checks = append(checks, check)
		}
	}
	return checks
}

func fieldFacts(target policy.Target) []string {
	facts := []string{}
	for _, check := range fieldChecks {
		if check.matches(target) {
			facts = append(facts, check.match)
		}
	}
	return facts
}

func (c fieldCheck) matches(target policy.Target) bool {
	value, found := target[c.field]
	if !found && c.resource == "networks" && c.field == "shared" {
		value, found = target[NetworkSharedField]
	}
	if !found || value == nil {
		return false
	}
	switch typed := value.(type) {
	case bool:
		return c.pattern == nil && typed == (c.value == "True")
	case string:
		if c.pattern != nil {
			return c.pattern.MatchString(typed)
		}
		return typed == c.value
	}
	return false
}
