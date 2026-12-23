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

// Keystone also deletes the users left without any name source.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/federation/backends/sql.py#L248-L300
func (r *Resources) deleteFederatedRows(match func(domain.UserFederatedAssociation) bool) {
	var affected []string
	for _, row := range r.userFederated {
		if match(row) {
			affected = append(affected, row.UserID)
		}
	}
	r.userFederated = slices.DeleteFunc(r.userFederated, match)
	for _, userID := range affected {
		index, found := r.userIndex(userID)
		if found && r.users[index].Shadow && !slices.ContainsFunc(r.userFederated,
			func(row domain.UserFederatedAssociation) bool { return row.UserID == userID }) {
			r.deleteUser(userID)
		}
	}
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
	if !r.users[current].Shadow {
		record.Name = r.users[current].Name
	}
	if !r.updateUser(record) {
		return false
	}
	r.userFederated[index].DisplayName = displayName
	return true
}

func (r *Resources) UpdateFederatedDisplayName(idpID, protocolID, uniqueID, displayName string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, row := range r.userFederated {
		if row.IdentityProviderID != idpID || row.ProtocolID != protocolID || row.UniqueID != uniqueID {
			continue
		}
		r.userFederated[i].DisplayName = displayName
		first := slices.IndexFunc(r.userFederated, func(other domain.UserFederatedAssociation) bool {
			return other.UserID == row.UserID
		})
		if user, found := r.userIndex(row.UserID); found && first == i && r.users[user].Shadow {
			r.users[user].Name = displayName
		}
	}
}
