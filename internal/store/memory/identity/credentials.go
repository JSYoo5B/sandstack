package identity

import (
	"slices"
	"sync"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type Credentials struct {
	mu          sync.Mutex
	credentials []domain.CredentialRecord
}

func NewCredentials() *Credentials {
	return &Credentials{}
}

func (c *Credentials) Add(credential domain.CredentialRecord) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	if slices.ContainsFunc(c.credentials, func(existing domain.CredentialRecord) bool {
		return existing.ID == credential.ID
	}) {
		return false
	}
	c.credentials = append(c.credentials, credential.Clone())
	return true
}

func (c *Credentials) Get(id string) (domain.CredentialRecord, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	i := slices.IndexFunc(c.credentials, func(credential domain.CredentialRecord) bool { return credential.ID == id })
	if i < 0 {
		return domain.CredentialRecord{}, false
	}
	return c.credentials[i].Clone(), true
}

func (c *Credentials) List() []domain.CredentialRecord {
	c.mu.Lock()
	defer c.mu.Unlock()

	credentials := make([]domain.CredentialRecord, 0, len(c.credentials))
	for _, credential := range c.credentials {
		credentials = append(credentials, credential.Clone())
	}
	return credentials
}

func (c *Credentials) Update(credential domain.CredentialRecord) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	i := slices.IndexFunc(c.credentials, func(existing domain.CredentialRecord) bool {
		return existing.ID == credential.ID
	})
	if i < 0 {
		return false
	}
	c.credentials[i] = credential.Clone()
	return true
}

func (c *Credentials) Remove(id string) bool {
	return c.removeWhere(func(credential domain.CredentialRecord) bool { return credential.ID == id })
}

func (c *Credentials) RemoveUser(userID string) {
	c.removeWhere(func(credential domain.CredentialRecord) bool { return credential.UserID == userID })
}

func (c *Credentials) RemoveProject(projectID string) {
	c.removeWhere(func(credential domain.CredentialRecord) bool { return credential.ProjectID == projectID })
}

func (c *Credentials) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.credentials = nil
}

func (c *Credentials) removeWhere(match func(domain.CredentialRecord) bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	before := len(c.credentials)
	c.credentials = slices.DeleteFunc(c.credentials, match)
	return len(c.credentials) != before
}
