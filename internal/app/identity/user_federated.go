package identity

import domain "github.com/JSYoo5B/sandstack/internal/domain/identity"

func federatedGroups(value any) []any {
	groups, _ := value.([]any)
	return groups
}

func (s *Service) validateUserFederatedReferences(groups []any) error {
	for _, raw := range groups {
		group, _ := raw.(map[string]any)
		providerID, _ := group["idp_id"].(string)
		if _, found := s.resources.GetIdentityProvider(providerID); !found {
			return ValidationError{Message: "Could not find Identity Provider: " + providerID}
		}
		protocols, _ := group["protocols"].([]any)
		for _, item := range protocols {
			protocol, _ := item.(map[string]any)
			protocolID, _ := protocol["protocol_id"].(string)
			if _, found := s.resources.GetProtocol(providerID, protocolID); !found {
				return ValidationError{Message: "Could not find federated protocol " + protocolID +
					" for Identity Provider: " + providerID + "."}
			}
		}
	}
	return nil
}

// Each association is a separate committed write after the local user change.
// Do not turn this loop into an atomic replacement: native failures retain the
// local change and all association rows written before the failing row.
func (s *Service) createUserFederatedAssociations(user domain.UserRecord, groups []any) error {
	for _, raw := range groups {
		group, _ := raw.(map[string]any)
		providerID, _ := group["idp_id"].(string)
		protocols, _ := group["protocols"].([]any)
		for _, item := range protocols {
			protocol, _ := item.(map[string]any)
			protocolID, _ := protocol["protocol_id"].(string)
			uniqueID, _ := protocol["unique_id"].(string)
			if err := validateFederationColumn("unique_id", uniqueID, 255); err != nil {
				return err
			}
			if err := validateFederationColumn("display_name", user.Name, 255); err != nil {
				return err
			}
			if !s.resources.CreateUserFederatedAssociation(domain.UserFederatedAssociation{
				UserID: user.ID, IdentityProviderID: providerID, ProtocolID: protocolID,
				UniqueID: uniqueID, DisplayName: user.Name,
			}) {
				return ConflictError{Kind: "federated_user", Details: "Duplicate entry"}
			}
		}
	}
	return nil
}

func (s *Service) withUserFederated(user domain.UserRecord) domain.UserRecord {
	user.Federated = nil
	for _, row := range s.resources.ListUserFederatedAssociations(user.ID) {
		index := -1
		for i, group := range user.Federated {
			if group.IdentityProviderID == row.IdentityProviderID {
				index = i
				break
			}
		}
		if index < 0 {
			index = len(user.Federated)
			user.Federated = append(user.Federated, domain.FederatedIdentity{IdentityProviderID: row.IdentityProviderID})
		}
		user.Federated[index].Protocols = append(user.Federated[index].Protocols, domain.FederatedProtocolReference{
			ProtocolID: row.ProtocolID, UniqueID: row.UniqueID,
		})
	}
	return user
}
