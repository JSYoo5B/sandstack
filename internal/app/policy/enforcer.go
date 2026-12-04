package policy

import (
	"errors"
	"fmt"
	"maps"
	"slices"
)

const (
	ScopeSystem  = "system"
	ScopeDomain  = "domain"
	ScopeProject = "project"
)

var (
	ErrForbidden     = errors.New("policy does not allow the action")
	ErrInvalidScope  = errors.New("token scope is not allowed by the policy")
	ErrUnknownRule   = errors.New("policy rule references an undefined rule")
	ErrRuleCycle     = errors.New("policy rule references itself")
	ErrDuplicateRule = errors.New("policy rule is defined more than once")
)

type RuleDefault struct {
	Name       string
	Check      string
	ScopeTypes []string
	Deprecated *DeprecatedRule
	Source     string
}

type DeprecatedRule struct {
	Name  string
	Check string
}

type Option func(*Enforcer)

func WithEnforceScope(enabled bool) Option {
	return func(e *Enforcer) { e.enforceScope = enabled }
}

func WithEnforceNewDefaults(enabled bool) Option {
	return func(e *Enforcer) { e.enforceNewDefaults = enabled }
}

type Enforcer struct {
	defaults           map[string]RuleDefault
	rules              map[string]Check
	enforceScope       bool
	enforceNewDefaults bool
}

type DeniedError struct {
	Action     string
	TokenScope string
	ScopeTypes []string
}

func (e *DeniedError) Error() string {
	if e.TokenScope != "" {
		return fmt.Sprintf("%s: %s token for %s (allowed %v)", ErrInvalidScope, e.TokenScope, e.Action, e.ScopeTypes)
	}
	return fmt.Sprintf("%s: %s", ErrForbidden, e.Action)
}

func (e *DeniedError) Is(target error) bool {
	return target == ErrForbidden || (target == ErrInvalidScope && e.TokenScope != "")
}

func NewEnforcer(defaults []RuleDefault, opts ...Option) (*Enforcer, error) {
	e := &Enforcer{
		defaults:           make(map[string]RuleDefault, len(defaults)),
		rules:              make(map[string]Check, len(defaults)),
		enforceScope:       true,
		enforceNewDefaults: true,
	}
	for _, opt := range opts {
		opt(e)
	}
	for _, rule := range defaults {
		if _, ok := e.defaults[rule.Name]; ok {
			return nil, fmt.Errorf("%w: %s", ErrDuplicateRule, rule.Name)
		}
		e.defaults[rule.Name] = rule
		e.rules[rule.Name] = e.effectiveCheck(rule)
	}
	for _, name := range slices.Sorted(maps.Keys(e.rules)) {
		if err := e.validate(e.rules[name], []string{name}); err != nil {
			return nil, err
		}
	}
	return e, nil
}

func (e *Enforcer) effectiveCheck(rule RuleDefault) Check {
	check := Parse(rule.Check)
	if e.enforceNewDefaults || rule.Deprecated == nil || rule.Deprecated.Check == rule.Check {
		return check
	}
	return &orCheck{rules: []Check{check, Parse(rule.Deprecated.Check)}}
}

func (e *Enforcer) validate(check Check, chain []string) error {
	switch c := check.(type) {
	case *ruleCheck:
		next, ok := e.rules[c.match]
		if !ok {
			return fmt.Errorf("%w: %s references %s", ErrUnknownRule, chain[len(chain)-1], c.match)
		}
		if slices.Contains(chain, c.match) {
			return fmt.Errorf("%w: %s", ErrRuleCycle, c.match)
		}
		return e.validate(next, slices.Concat(chain, []string{c.match}))
	case *notCheck:
		return e.validate(c.rule, chain)
	case *andCheck:
		return e.validateAll(c.rules, chain)
	case *orCheck:
		return e.validateAll(c.rules, chain)
	}
	return nil
}

func (e *Enforcer) validateAll(checks []Check, chain []string) error {
	for _, check := range checks {
		if err := e.validate(check, chain); err != nil {
			return err
		}
	}
	return nil
}

func (e *Enforcer) lookup(name string) (Check, bool) {
	check, ok := e.rules[name]
	return check, ok
}

func (e *Enforcer) Rule(name string) (RuleDefault, bool) {
	rule, ok := e.defaults[name]
	return rule, ok
}

func (e *Enforcer) Enforce(action string, target Target, creds map[string]any) error {
	values := maps.Clone(creds)
	if values == nil {
		values = map[string]any{}
	}
	if truthy(values["system_scope"]) {
		values["system"] = values["system_scope"]
	}

	check, ok := e.rules[action]
	if !ok {
		return &DeniedError{Action: action}
	}
	rule := e.defaults[action]
	if e.enforceScope && len(rule.ScopeTypes) > 0 {
		scope := TokenScope(values)
		if !slices.Contains(rule.ScopeTypes, scope) {
			return &DeniedError{Action: action, TokenScope: scope, ScopeTypes: slices.Clone(rule.ScopeTypes)}
		}
	}
	if target == nil {
		target = Target{}
	}
	if !check.check(target, values, e) {
		return &DeniedError{Action: action}
	}
	return nil
}

func (e *Enforcer) Allowed(action string, target Target, creds map[string]any) bool {
	return e.Enforce(action, target, creds) == nil
}

func TokenScope(creds map[string]any) string {
	switch {
	case truthy(creds["system"]) || truthy(creds["system_scope"]):
		return ScopeSystem
	case truthy(creds["domain_id"]):
		return ScopeDomain
	}
	return ScopeProject
}
