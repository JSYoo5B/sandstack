package identity

import "slices"

type UserFederatedAssociation struct {
	UserID             string
	IdentityProviderID string
	ProtocolID         string
	UniqueID           string
	DisplayName        string
}

type FederatedIdentity struct {
	IdentityProviderID string
	Protocols          []FederatedProtocolReference
}

type FederatedProtocolReference struct {
	ProtocolID string
	UniqueID   string
}

func (f FederatedIdentity) Clone() FederatedIdentity {
	f.Protocols = slices.Clone(f.Protocols)
	return f
}
