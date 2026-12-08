package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (r *Resources) CreateProtocol(record domain.FederationProtocol) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !slices.ContainsFunc(r.identityProviders, func(p domain.IdentityProvider) bool {
		return p.ID == record.IdentityProviderID
	}) {
		return false
	}
	if slices.ContainsFunc(r.federationProtocols, func(p domain.FederationProtocol) bool {
		return p.ID == record.ID && p.IdentityProviderID == record.IdentityProviderID
	}) {
		return false
	}
	r.federationProtocols = append(r.federationProtocols, record.Clone())
	return true
}

func (r *Resources) GetProtocol(idpID, id string) (domain.FederationProtocol, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, record := range r.federationProtocols {
		if record.ID == id && record.IdentityProviderID == idpID {
			return record.Clone(), true
		}
	}
	return domain.FederationProtocol{}, false
}

func (r *Resources) ListProtocols(idpID string) []domain.FederationProtocol {
	r.mu.Lock()
	defer r.mu.Unlock()
	records := []domain.FederationProtocol{}
	for _, record := range r.federationProtocols {
		if record.IdentityProviderID == idpID {
			records = append(records, record.Clone())
		}
	}
	return records
}

func (r *Resources) UpdateProtocol(record domain.FederationProtocol) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, existing := range r.federationProtocols {
		if existing.ID == record.ID && existing.IdentityProviderID == record.IdentityProviderID {
			r.federationProtocols[i] = record.Clone()
			return true
		}
	}
	return false
}

func (r *Resources) DeleteProtocol(idpID, id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	index := slices.IndexFunc(r.federationProtocols, func(record domain.FederationProtocol) bool {
		return record.ID == id && record.IdentityProviderID == idpID
	})
	if index < 0 {
		return false
	}
	r.userFederated = slices.DeleteFunc(r.userFederated, func(row domain.UserFederatedAssociation) bool {
		return row.IdentityProviderID == idpID && row.ProtocolID == id
	})
	r.federationProtocols = slices.Delete(r.federationProtocols, index, index+1)
	return true
}
