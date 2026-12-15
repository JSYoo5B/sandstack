package identity

import (
	"fmt"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (s *Service) CreateProtocol(
	token, idpID, id string, body map[string]any,
) (domain.FederationProtocol, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:create_protocol"}); err != nil {
		return domain.FederationProtocol{}, err
	}
	mappingID, err := s.protocolMapping(body)
	if err != nil {
		return domain.FederationProtocol{}, err
	}
	if _, err := s.identityProvider(idpID); err != nil {
		return domain.FederationProtocol{}, err
	}
	if err := validateFederationColumn("id", id, 64); err != nil {
		return domain.FederationProtocol{}, err
	}
	record := domain.FederationProtocol{
		ID: id, IdentityProviderID: idpID, MappingID: mappingID, RemoteIDAttribute: limitString(body["remote_id_attribute"]),
	}
	if !s.resources.CreateProtocol(record) {
		return domain.FederationProtocol{}, ConflictError{Kind: "federation_protocol", Details: "Duplicate entry found with ID " + id}
	}
	return record.Clone(), nil
}

func (s *Service) GetProtocol(token, idpID, id string) (domain.FederationProtocol, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:get_protocol"}); err != nil {
		return domain.FederationProtocol{}, err
	}
	return s.protocol(idpID, id)
}

func (s *Service) ListProtocols(token, idpID string) ([]domain.FederationProtocol, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:list_protocols"}); err != nil {
		return nil, err
	}
	return s.resources.ListProtocols(idpID), nil
}

func (s *Service) UpdateProtocol(
	token, idpID, id string, body map[string]any,
) (domain.FederationProtocol, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:update_protocol"}); err != nil {
		return domain.FederationProtocol{}, err
	}
	mappingID, err := s.protocolMapping(body)
	if err != nil {
		return domain.FederationProtocol{}, err
	}
	record, err := s.protocol(idpID, id)
	if err != nil {
		return domain.FederationProtocol{}, err
	}
	record.MappingID = mappingID
	if value, present := body["remote_id_attribute"]; present {
		record.RemoteIDAttribute = limitString(value)
	}
	if !s.resources.UpdateProtocol(record) {
		return domain.FederationProtocol{}, protocolMissing(idpID, id)
	}
	return record.Clone(), nil
}

func (s *Service) DeleteProtocol(token, idpID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:delete_protocol"}); err != nil {
		return err
	}
	if !s.resources.DeleteProtocol(idpID, id) {
		return protocolMissing(idpID, id)
	}
	return nil
}

func (s *Service) protocolMapping(body map[string]any) (string, error) {
	value, present := body["mapping_id"]
	if !present {
		return "", ErrUnexpected
	}
	id, _ := value.(string)
	if _, found := s.resources.GetMapping(id); !found {
		return "", ValidationError{Message: "Invalid mapping id: " + id}
	}
	return id, nil
}

func (s *Service) protocol(idpID, id string) (domain.FederationProtocol, error) {
	record, found := s.resources.GetProtocol(idpID, id)
	if !found {
		return domain.FederationProtocol{}, protocolMissing(idpID, id)
	}
	return record, nil
}

func protocolMissing(idpID, id string) error {
	return MissingError{Message: fmt.Sprintf("Could not find federated protocol %s for Identity Provider: %s.", id, idpID)}
}
