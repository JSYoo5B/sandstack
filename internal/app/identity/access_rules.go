package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const accessRuleInUseMessage = "May not delete access rule in use"

type AccessRuleFilter struct {
	Service string
	Path    string
	Method  string
	Limit   string
	Inexact []ListFilter
}

func (f AccessRuleFilter) matches(rule domain.AccessRule) bool {
	return (f.Service == "" || rule.Service == f.Service) &&
		(f.Path == "" || rule.Path == f.Path) &&
		(f.Method == "" || rule.Method == f.Method) &&
		matchStoredFilters(f.Inexact, accessRuleAttributes(rule), accessRuleColumnLengths)
}

func accessRuleAttributes(rule domain.AccessRule) map[string]any {
	return map[string]any{"service": rule.Service, "path": rule.Path, "method": rule.Method}
}

func blockDelegatedApplicationCredentials(current session) error {
	if current.credential != nil {
		return nil
	}
	if current.delegated() {
		return RefusedError{Message: forbiddenMessage}
	}
	return nil
}

func (s *Service) resolveAccessRules(
	userID string, request domain.ApplicationCredentialRequest,
) ([]domain.AccessRule, []domain.AccessRule, error) {
	var resolved, created []domain.AccessRule
	for index, rule := range request.AccessRules {
		rule.UserID = userID
		if rule.ID == "" {
			id, err := s.newResourceID()
			if err != nil {
				return nil, nil, err
			}
			rule.ID = id
		}
		existing, found := s.credentials.GetAccessRule(rule.ID)
		if !found {
			if i := slices.IndexFunc(created, func(c domain.AccessRule) bool { return c.ID == rule.ID }); i >= 0 {
				existing, found = created[i], true
			}
		}
		if found && existing.UserID != userID {
			return nil, nil, NotFoundError{Kind: "Access Rule", ID: rule.ID}
		}
		if !found && slices.Contains(request.IncompleteAccessRules, index) {
			return nil, nil, ErrUnexpected
		}
		if !found {
			existing, found = s.findAccessRule(rule, created)
		}
		if !found {
			existing = rule
			created = append(created, rule)
		}
		resolved = append(resolved, existing)
	}
	return resolved, created, nil
}

func (s *Service) findAccessRule(rule domain.AccessRule, pending []domain.AccessRule) (domain.AccessRule, bool) {
	for _, candidate := range append(s.credentials.ListAccessRules(rule.UserID), pending...) {
		if candidate.SameRule(rule) {
			return candidate, true
		}
	}
	return domain.AccessRule{}, false
}

func (s *Service) ListAccessRules(token, userID string, filter AccessRuleFilter) ([]domain.AccessRule, error) {
	rules, _, err := s.ListAccessRulesPage(token, userID, filter)
	return rules, err
}

func (s *Service) ListAccessRulesPage(
	token, userID string, filter AccessRuleFilter,
) ([]domain.AccessRule, ListPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorizeAccessRules(token, userID, "identity:list_access_rules"); err != nil {
		return nil, ListPage{}, err
	}
	rules := slices.DeleteFunc(s.credentials.ListAccessRules(userID), func(rule domain.AccessRule) bool {
		return !filter.matches(rule) || !matchDeferredFilters(filter.Inexact, accessRuleAttributes(rule))
	})
	return limitPage(rules, filter.Limit)
}

func (s *Service) GetAccessRule(token, userID, ruleID string) (domain.AccessRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorizeAccessRules(token, userID, "identity:get_access_rule"); err != nil {
		return domain.AccessRule{}, err
	}
	return s.ownedAccessRule(userID, ruleID)
}

func (s *Service) DeleteAccessRule(token, userID, ruleID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorizeAccessRules(token, userID, "identity:delete_access_rule"); err != nil {
		return err
	}
	rule, err := s.ownedAccessRule(userID, ruleID)
	if err != nil {
		return err
	}
	for _, credential := range s.credentials.List(rule.UserID, "") {
		if slices.ContainsFunc(credential.AccessRules, func(used domain.AccessRule) bool { return used.ID == rule.ID }) {
			return RefusedError{Message: accessRuleInUseMessage}
		}
	}
	s.credentials.RemoveAccessRule(rule.ID)
	return nil
}

func (s *Service) authorizeAccessRules(token, userID, action string) error {
	current, err := s.session(token)
	if err != nil {
		return err
	}
	request := PolicyRequest{Action: action, PathParams: map[string]string{"user_id": userID}}
	if user, found := s.resources.GetUser(userID); found {
		request.Target = map[string]any{"user": UserTarget(user)}
	}
	if err := s.enforce(current, request); err != nil {
		return err
	}
	return blockDelegatedApplicationCredentials(current)
}

func (s *Service) ownedAccessRule(userID, ruleID string) (domain.AccessRule, error) {
	rule, found := s.credentials.GetAccessRule(ruleID)
	if !found || rule.UserID != userID {
		return domain.AccessRule{}, NotFoundError{Kind: "Access Rule", ID: ruleID}
	}
	return rule, nil
}

func (s *Service) purgeApplicationCredentials(userID string) {
	for _, credential := range s.credentials.List(userID, "") {
		s.credentials.Remove(credential.ID)
	}
	for _, rule := range s.credentials.ListAccessRules(userID) {
		s.credentials.RemoveAccessRule(rule.ID)
	}
}
