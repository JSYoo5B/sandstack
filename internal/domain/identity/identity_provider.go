package identity

import (
	"math/big"
	"slices"
)

type IdentityProvider struct {
	ID               string
	DomainID         string
	Enabled          bool
	Description      *string
	RemoteIDs        []string
	AuthorizationTTL *big.Int
}

func (p IdentityProvider) Clone() IdentityProvider {
	p.Description = cloneString(p.Description)
	p.RemoteIDs = slices.Clone(p.RemoteIDs)
	if p.AuthorizationTTL != nil {
		p.AuthorizationTTL = new(big.Int).Set(p.AuthorizationTTL)
	}
	return p
}

type FederationProtocol struct {
	ID                 string
	IdentityProviderID string
	MappingID          string
	RemoteIDAttribute  *string
}

func (p FederationProtocol) Clone() FederationProtocol {
	p.RemoteIDAttribute = cloneString(p.RemoteIDAttribute)
	return p
}
