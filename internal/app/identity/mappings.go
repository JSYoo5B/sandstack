package identity

import (
	"fmt"
	"unicode/utf8"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (s *Service) CreateMapping(
	token, id string, body map[string]any, check func() error,
) (domain.Mapping, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:create_mapping"}); err != nil {
		return domain.Mapping{}, err
	}
	if check != nil {
		if err := check(); err != nil {
			return domain.Mapping{}, err
		}
	}
	if err := validateMappingID(id); err != nil {
		return domain.Mapping{}, err
	}
	record := mappingFromBody(id, body)
	if !s.resources.CreateMapping(record) {
		return domain.Mapping{}, ConflictError{Kind: "mapping", Details: "Duplicate entry"}
	}
	return record, nil
}

func (s *Service) GetMapping(token, id string) (domain.Mapping, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:get_mapping"}); err != nil {
		return domain.Mapping{}, err
	}
	return s.mapping(id)
}

func (s *Service) ListMappings(token string) ([]domain.Mapping, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:list_mappings"}); err != nil {
		return nil, err
	}
	records := s.resources.ListMappings()
	if records == nil {
		records = []domain.Mapping{}
	}
	return records, nil
}

func (s *Service) UpdateMapping(
	token, id string, body map[string]any, check func() error,
) (domain.Mapping, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:update_mapping"}); err != nil {
		return domain.Mapping{}, err
	}
	if check != nil {
		if err := check(); err != nil {
			return domain.Mapping{}, err
		}
	}
	if _, err := s.mapping(id); err != nil {
		return domain.Mapping{}, err
	}
	if err := validateMappingID(id); err != nil {
		return domain.Mapping{}, err
	}
	record := mappingFromBody(id, body)
	if !s.resources.UpdateMapping(record) {
		return domain.Mapping{}, mappingMissing(id)
	}
	return record, nil
}

func (s *Service) DeleteMapping(token, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:delete_mapping"}); err != nil {
		return err
	}
	if !s.resources.DeleteMapping(id) {
		return mappingMissing(id)
	}
	return nil
}

func (s *Service) mapping(id string) (domain.Mapping, error) {
	record, found := s.resources.GetMapping(id)
	if !found {
		return domain.Mapping{}, mappingMissing(id)
	}
	return record, nil
}

// Body has already been normalized, defaulted, and validated by the API check.
func mappingFromBody(id string, body map[string]any) domain.Mapping {
	version, _ := body["schema_version"].(string)
	rules, _ := body["rules"].([]any)
	return domain.Mapping{ID: id, SchemaVersion: version, Rules: rules}.Clone()
}

func validateMappingID(id string) error {
	if utf8.RuneCountInString(id) > 64 {
		return ValidationError{Message: fmt.Sprintf(
			"String length exceeded. The length of string '%s' exceeds the limit of column id(CHAR(64)).", id)}
	}
	return nil
}

func mappingMissing(id string) error { return NotFoundError{Kind: "mapping", ID: id} }
