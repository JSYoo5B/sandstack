package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (r *Resources) CreateIdentityProvider(record domain.IdentityProvider) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if slices.ContainsFunc(r.identityProviders, func(p domain.IdentityProvider) bool { return p.ID == record.ID }) ||
		r.remoteIDConflict(record) {
		return false
	}
	r.identityProviders = append(r.identityProviders, record.Clone())
	return true
}

func (r *Resources) GetIdentityProvider(id string) (domain.IdentityProvider, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, record := range r.identityProviders {
		if record.ID == id {
			return sortedIdentityProvider(record), true
		}
	}
	return domain.IdentityProvider{}, false
}

func (r *Resources) ListIdentityProviders() []domain.IdentityProvider {
	r.mu.Lock()
	defer r.mu.Unlock()
	records := make([]domain.IdentityProvider, 0, len(r.identityProviders))
	for _, record := range r.identityProviders {
		records = append(records, sortedIdentityProvider(record))
	}
	return records
}

func (r *Resources) UpdateIdentityProvider(record domain.IdentityProvider) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.remoteIDConflict(record) {
		return false
	}
	for i, existing := range r.identityProviders {
		if existing.ID == record.ID {
			record.DomainID = existing.DomainID
			r.identityProviders[i] = record.Clone()
			return true
		}
	}
	return false
}

func (r *Resources) DeleteIdentityProvider(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.deleteIdentityProvider(id)
}

func (r *Resources) deleteIdentityProvider(id string) bool {
	index := slices.IndexFunc(r.identityProviders, func(record domain.IdentityProvider) bool { return record.ID == id })
	if index < 0 {
		return false
	}
	r.federationProtocols = slices.DeleteFunc(r.federationProtocols, func(protocol domain.FederationProtocol) bool {
		return protocol.IdentityProviderID == id
	})
	r.userFederated = slices.DeleteFunc(r.userFederated, func(row domain.UserFederatedAssociation) bool {
		return row.IdentityProviderID == id
	})
	r.expiringMemberships = slices.DeleteFunc(r.expiringMemberships, func(m domain.ExpiringMembership) bool {
		return m.IdentityProviderID == id
	})
	r.identityProviders = slices.Delete(r.identityProviders, index, index+1)
	return true
}

func (r *Resources) remoteIDConflict(record domain.IdentityProvider) bool {
	for i, remoteID := range record.RemoteIDs {
		if slices.Contains(record.RemoteIDs[:i], remoteID) {
			return true
		}
		for _, other := range r.identityProviders {
			if other.ID != record.ID && slices.Contains(other.RemoteIDs, remoteID) {
				return true
			}
		}
	}
	return false
}

func sortedIdentityProvider(record domain.IdentityProvider) domain.IdentityProvider {
	record = record.Clone()
	slices.Sort(record.RemoteIDs)
	return record
}
