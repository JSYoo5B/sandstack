package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (r *Resources) VerifyExpiringMembership(record domain.ExpiringMembership) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	for i, existing := range r.expiringMemberships {
		if existing.UserID == record.UserID && existing.GroupID == record.GroupID {
			r.expiringMemberships[i].LastVerified = record.LastVerified
			return false
		}
	}
	r.expiringMemberships = append(r.expiringMemberships, record)
	return true
}

func (r *Resources) RemoveStaleExpiringMemberships(userID, idpID string, keepGroupIDs []string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	before := len(r.expiringMemberships)
	r.expiringMemberships = slices.DeleteFunc(r.expiringMemberships, func(m domain.ExpiringMembership) bool {
		return m.UserID == userID && m.IdentityProviderID == idpID && !slices.Contains(keepGroupIDs, m.GroupID)
	})
	return len(r.expiringMemberships) != before
}

func (r *Resources) ListExpiringMemberships(userID string) []domain.ExpiringMembership {
	r.mu.Lock()
	defer r.mu.Unlock()

	var records []domain.ExpiringMembership
	for _, record := range r.expiringMemberships {
		if record.UserID == userID {
			records = append(records, record)
		}
	}
	return records
}

func (r *Resources) ListExpiringMembershipUserIDs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	var ids []string
	for _, record := range r.expiringMemberships {
		if !slices.Contains(ids, record.UserID) {
			ids = append(ids, record.UserID)
		}
	}
	return ids
}
