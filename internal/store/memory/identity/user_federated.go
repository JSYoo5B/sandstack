package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (r *Resources) CreateUserFederatedAssociation(record domain.UserFederatedAssociation) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, found := r.userIndex(record.UserID); !found {
		return false
	}
	if !slices.ContainsFunc(r.federationProtocols, func(p domain.FederationProtocol) bool {
		return p.IdentityProviderID == record.IdentityProviderID && p.ID == record.ProtocolID
	}) {
		return false
	}
	if slices.ContainsFunc(r.userFederated, func(existing domain.UserFederatedAssociation) bool {
		return existing.IdentityProviderID == record.IdentityProviderID &&
			existing.ProtocolID == record.ProtocolID && existing.UniqueID == record.UniqueID
	}) {
		return false
	}
	r.userFederated = append(r.userFederated, record)
	return true
}

func (r *Resources) ListUserFederatedAssociations(userID string) []domain.UserFederatedAssociation {
	r.mu.Lock()
	defer r.mu.Unlock()
	records := []domain.UserFederatedAssociation{}
	for _, record := range r.userFederated {
		if record.UserID == userID {
			records = append(records, record)
		}
	}
	return records
}

func (r *Resources) ListFederatedAssociations() []domain.UserFederatedAssociation {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.userFederated)
}

func (r *Resources) DeleteUserFederatedAssociations(userID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.userFederated = slices.DeleteFunc(r.userFederated, func(record domain.UserFederatedAssociation) bool {
		return record.UserID == userID
	})
}

func (r *Resources) UpdateUserWithFederatedName(record domain.UserRecord) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	index := slices.IndexFunc(r.userFederated, func(row domain.UserFederatedAssociation) bool {
		return row.UserID == record.ID
	})
	if index < 0 {
		return r.updateUser(record)
	}
	current, found := r.userIndex(record.ID)
	if !found {
		return false
	}
	displayName := record.Name
	record.Name = r.users[current].Name
	if !r.updateUser(record) {
		return false
	}
	r.userFederated[index].DisplayName = displayName
	return true
}
