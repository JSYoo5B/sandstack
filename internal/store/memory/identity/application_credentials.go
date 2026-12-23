package identity

import (
	"slices"
	"sync"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type ApplicationCredentials struct {
	mu          sync.Mutex
	credentials []domain.ApplicationCredential
	accessRules []domain.AccessRule
}

func NewApplicationCredentials() *ApplicationCredentials {
	return &ApplicationCredentials{}
}

func (a *ApplicationCredentials) Add(credential domain.ApplicationCredential) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	if slices.ContainsFunc(a.credentials, func(existing domain.ApplicationCredential) bool {
		return existing.ID == credential.ID ||
			(existing.UserID == credential.UserID && existing.Name == credential.Name)
	}) {
		return false
	}
	a.credentials = append(a.credentials, credential.Clone())
	return true
}

func (a *ApplicationCredentials) Get(id string) (domain.ApplicationCredential, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	i := slices.IndexFunc(a.credentials, func(c domain.ApplicationCredential) bool { return c.ID == id })
	if i < 0 {
		return domain.ApplicationCredential{}, false
	}
	return a.credentials[i].Clone(), true
}

func (a *ApplicationCredentials) List(userID, name string) []domain.ApplicationCredential {
	a.mu.Lock()
	defer a.mu.Unlock()

	var matches []domain.ApplicationCredential
	for _, credential := range a.credentials {
		if credential.UserID == userID && (name == "" || credential.Name == name) {
			matches = append(matches, credential.Clone())
		}
	}
	return matches
}

func (a *ApplicationCredentials) ListAll() []domain.ApplicationCredential {
	a.mu.Lock()
	defer a.mu.Unlock()

	all := make([]domain.ApplicationCredential, 0, len(a.credentials))
	for _, credential := range a.credentials {
		all = append(all, credential.Clone())
	}
	return all
}

func (a *ApplicationCredentials) Remove(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	before := len(a.credentials)
	a.credentials = slices.DeleteFunc(a.credentials, func(c domain.ApplicationCredential) bool { return c.ID == id })
	return len(a.credentials) != before
}

func (a *ApplicationCredentials) Clear() {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.credentials = nil
	a.accessRules = nil
}

func (a *ApplicationCredentials) AddAccessRule(rule domain.AccessRule) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	if slices.ContainsFunc(a.accessRules, func(existing domain.AccessRule) bool {
		return existing.ID == rule.ID || existing.SameRule(rule)
	}) {
		return false
	}
	a.accessRules = append(a.accessRules, rule)
	return true
}

func (a *ApplicationCredentials) GetAccessRule(id string) (domain.AccessRule, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	i := slices.IndexFunc(a.accessRules, func(rule domain.AccessRule) bool { return rule.ID == id })
	if i < 0 {
		return domain.AccessRule{}, false
	}
	return a.accessRules[i], true
}

func (a *ApplicationCredentials) ListAccessRules(userID string) []domain.AccessRule {
	a.mu.Lock()
	defer a.mu.Unlock()

	rules := []domain.AccessRule{}
	for _, rule := range a.accessRules {
		if rule.UserID == userID {
			rules = append(rules, rule)
		}
	}
	return rules
}

func (a *ApplicationCredentials) RemoveAccessRule(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	before := len(a.accessRules)
	a.accessRules = slices.DeleteFunc(a.accessRules, func(rule domain.AccessRule) bool { return rule.ID == id })
	return len(a.accessRules) != before
}
