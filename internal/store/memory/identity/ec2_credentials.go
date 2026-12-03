package identity

import (
	"slices"
	"sync"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type EC2Credentials struct {
	mu          sync.Mutex
	credentials []domain.EC2Credential
}

func NewEC2Credentials() *EC2Credentials {
	return &EC2Credentials{}
}

func (e *EC2Credentials) Add(credential domain.EC2Credential) bool {
	e.mu.Lock()
	defer e.mu.Unlock()

	if slices.ContainsFunc(e.credentials, func(existing domain.EC2Credential) bool {
		return existing.Access == credential.Access
	}) {
		return false
	}
	e.credentials = append(e.credentials, credential)
	return true
}

func (e *EC2Credentials) Get(access string) (domain.EC2Credential, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	i := slices.IndexFunc(e.credentials, func(c domain.EC2Credential) bool { return c.Access == access })
	if i < 0 {
		return domain.EC2Credential{}, false
	}
	return e.credentials[i], true
}

func (e *EC2Credentials) ListForUser(userID string) []domain.EC2Credential {
	e.mu.Lock()
	defer e.mu.Unlock()

	matches := []domain.EC2Credential{}
	for _, credential := range e.credentials {
		if credential.UserID == userID {
			matches = append(matches, credential)
		}
	}
	return matches
}

func (e *EC2Credentials) Remove(access string) bool {
	return e.removeWhere(func(c domain.EC2Credential) bool { return c.Access == access })
}

func (e *EC2Credentials) RemoveUser(userID string) {
	e.removeWhere(func(c domain.EC2Credential) bool { return c.UserID == userID })
}

func (e *EC2Credentials) RemoveProject(projectID string) {
	e.removeWhere(func(c domain.EC2Credential) bool { return c.ProjectID == projectID })
}

func (e *EC2Credentials) Clear() {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.credentials = nil
}

func (e *EC2Credentials) removeWhere(match func(domain.EC2Credential) bool) bool {
	e.mu.Lock()
	defer e.mu.Unlock()

	before := len(e.credentials)
	e.credentials = slices.DeleteFunc(e.credentials, match)
	return len(e.credentials) != before
}
