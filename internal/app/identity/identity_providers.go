package identity

import (
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"unicode/utf8"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

var IdentityProviderListFilters = []string{"id", "enabled"}

var identityProviderColumns = catalogColumns{
	names:   []string{"id", "enabled", "description", "domain_id", "authorization_ttl"},
	lengths: map[string]int{"id": 64, "domain_id": 64},
}

type IdentityProviderPage struct {
	IdentityProviders []domain.IdentityProvider
	Truncated         bool
}

func (s *Service) CreateIdentityProvider(
	token, id string, body map[string]any,
) (domain.IdentityProvider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:create_identity_provider"}); err != nil {
		return domain.IdentityProvider{}, err
	}
	domainID, _ := body["domain_id"].(string)
	automatic := domainID == ""
	if automatic {
		var err error
		domainID, err = s.newUUID4Hex()
		if err != nil {
			return domain.IdentityProvider{}, err
		}
		description := "Auto generated federated domain for Identity Provider: " + id
		if !s.resources.CreateDomain(domain.DomainRecord{
			ID: domainID, Name: domainID, Description: &description, Enabled: true,
			Tags: []string{}, Options: domain.Attributes{}, Extra: domain.Attributes{},
		}) {
			return domain.IdentityProvider{}, domainNameConflict(domainID)
		}
	} else if _, found := s.resources.GetDomain(domainID); !found {
		return domain.IdentityProvider{}, NotFoundError{Kind: "domain", ID: domainID}
	}
	// Only backend conflicts roll back an automatically created domain. Model
	// length and Boolean-binding errors deliberately leave that domain behind.
	if err := validateFederationColumn("id", id, 64); err != nil {
		return domain.IdentityProvider{}, err
	}
	record := domain.IdentityProvider{ID: id, DomainID: domainID, RemoteIDs: []string{}}
	if err := applyIdentityProvider(&record, body); err != nil {
		return domain.IdentityProvider{}, err
	}
	conflict := s.identityProviderConflict(record, true)
	if conflict == nil && !s.resources.CreateIdentityProvider(record) {
		conflict = ConflictError{Kind: "identity_provider", Details: "Duplicate entry"}
	}
	if conflict != nil {
		if automatic {
			s.resources.DeleteDomain(domainID)
		}
		return domain.IdentityProvider{}, conflict
	}
	return record.Clone(), nil
}

func (s *Service) GetIdentityProvider(token, id string) (domain.IdentityProvider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:get_identity_provider"}); err != nil {
		return domain.IdentityProvider{}, err
	}
	return s.identityProvider(id)
}

func (s *Service) ListIdentityProviders(token string, filters ListFilters) ([]domain.IdentityProvider, error) {
	page, err := s.ListIdentityProvidersPage(token, filters, nil)
	return page.IdentityProviders, err
}

func (s *Service) ListIdentityProvidersPage(
	token string, filters ListFilters, limit *int,
) (IdentityProviderPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{
		Action: "identity:list_identity_providers", Filters: filters.Policy,
	}); err != nil {
		return IdentityProviderPage{}, err
	}
	if limit != nil && *limit < 0 {
		return IdentityProviderPage{}, ErrUnexpected
	}
	sqlFilters, controllerFilters := identityProviderListFilters(filters)
	records := filterRecords(
		s.resources.ListIdentityProviders(), sqlFilters, identityProviderColumns, IdentityProviderTarget,
	)
	for _, filter := range controllerFilters.Filters {
		if len(records) != 0 && filter.Name == "enabled" {
			if filter.CaseSensitive && filter.Comparator == "contains" {
				return IdentityProviderPage{}, ValidationError{Message: "argument of type 'bool' is not iterable"}
			}
			if !filter.CaseSensitive || knownComparator(filter.Comparator) {
				return IdentityProviderPage{}, ErrUnexpected
			}
		}
		records = filterRecords(
			records, ListFilters{Filters: []ListFilter{filter}}, catalogColumns{}, IdentityProviderTarget,
		)
	}
	page := IdentityProviderPage{IdentityProviders: records}
	if limit != nil && len(records) > *limit {
		page.IdentityProviders = records[:*limit]
		page.Truncated = true
	}
	return page, nil
}

func (s *Service) UpdateIdentityProvider(
	token, id string, body map[string]any,
) (domain.IdentityProvider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:update_identity_provider"}); err != nil {
		return domain.IdentityProvider{}, err
	}
	record, err := s.identityProvider(id)
	if err != nil {
		return domain.IdentityProvider{}, err
	}
	if err := validateFederationColumn("id", id, 64); err != nil {
		return domain.IdentityProvider{}, err
	}
	if err := applyIdentityProvider(&record, body); err != nil {
		return domain.IdentityProvider{}, err
	}
	if err := s.identityProviderConflict(record, false); err != nil {
		return domain.IdentityProvider{}, err
	}
	if !s.resources.UpdateIdentityProvider(record) {
		return domain.IdentityProvider{}, ConflictError{Kind: "identity_provider", Details: "Duplicate entry"}
	}
	return record.Clone(), nil
}

func (s *Service) DeleteIdentityProvider(token, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:delete_identity_provider"}); err != nil {
		return err
	}
	if !s.resources.DeleteIdentityProvider(id) {
		return identityProviderMissing(id)
	}
	return nil
}

func (s *Service) identityProvider(id string) (domain.IdentityProvider, error) {
	record, found := s.resources.GetIdentityProvider(id)
	if !found {
		return domain.IdentityProvider{}, identityProviderMissing(id)
	}
	return record, nil
}

func (s *Service) identityProviderConflict(record domain.IdentityProvider, creating bool) error {
	if creating {
		if _, found := s.resources.GetIdentityProvider(record.ID); found {
			return ConflictError{Kind: "identity_provider", Details: "Duplicate entry: " + record.ID}
		}
	}
	for i, remote := range record.RemoteIDs {
		if slices.Contains(record.RemoteIDs[:i], remote) {
			return ConflictError{Kind: "identity_provider", Details: "Duplicate remote ID: " + remote}
		}
		for _, other := range s.resources.ListIdentityProviders() {
			if other.ID != record.ID && slices.Contains(other.RemoteIDs, remote) {
				return ConflictError{Kind: "identity_provider", Details: "Duplicate remote ID: " + remote}
			}
		}
	}
	return nil
}

func applyIdentityProvider(record *domain.IdentityProvider, body map[string]any) error {
	if value, present := body["enabled"]; present {
		enabled, valid := value.(bool)
		if !valid {
			return ErrUnexpected
		}
		record.Enabled = enabled
	}
	if value, present := body["description"]; present {
		record.Description = limitString(value)
	}
	if value, present := body["remote_ids"]; present {
		record.RemoteIDs = []string{}
		if values, ok := value.([]any); ok {
			for _, item := range values {
				if remote, ok := item.(string); ok {
					record.RemoteIDs = append(record.RemoteIDs, remote)
				}
			}
		} else if values, ok := value.([]string); ok {
			record.RemoteIDs = slices.Clone(values)
		}
	}
	if value, present := body["authorization_ttl"]; present {
		record.AuthorizationTTL = nil
		if value != nil {
			ttl, valid := identityProviderInteger(value)
			if !valid {
				return ErrUnexpected
			}
			record.AuthorizationTTL = ttl
		}
	}
	return nil
}

func identityProviderInteger(value any) (*big.Int, bool) {
	switch number := value.(type) {
	case *big.Int:
		if number == nil {
			return nil, true
		}
		return new(big.Int).Set(number), number.Sign() >= 0
	case json.Number:
		rational, valid := new(big.Rat).SetString(string(number))
		if valid && rational.IsInt() && rational.Sign() >= 0 {
			return new(big.Int).Set(rational.Num()), true
		}
	case int:
		return big.NewInt(int64(number)), number >= 0
	case int64:
		return big.NewInt(number), number >= 0
	}
	return nil, false
}

func validateFederationColumn(column, value string, maximum int) error {
	if utf8.RuneCountInString(value) > maximum {
		return ValidationError{Message: fmt.Sprintf(
			"String length exceeded. The length of string '%s' exceeds the limit of column %s(CHAR(%d)).",
			value, column, maximum)}
	}
	return nil
}

func identityProviderMissing(id string) error {
	return NotFoundError{Kind: "Identity Provider", ID: id}
}

func IdentityProviderTarget(record domain.IdentityProvider) map[string]any {
	return map[string]any{"id": record.ID, "enabled": record.Enabled, "description": record.Description,
		"domain_id": record.DomainID, "authorization_ttl": record.AuthorizationTTL}
}

// Exact Boolean values are converted using attr_as_boolean; inexact Boolean
// operations left by SQL reach the controller's Python string operations.
func identityProviderListFilters(filters ListFilters) (ListFilters, ListFilters) {
	sqlFilters := ListFilters{Policy: filters.Policy}
	controllerFilters := ListFilters{}
	for _, filter := range filters.Filters {
		if filter.Name == "enabled" && filter.Comparator == comparatorEquals {
			filter.Value = pythontext.TrimSpace(filter.Value)
		}
		if slices.Contains(identityProviderColumns.names, filter.Name) && filter.storageSatisfies() {
			sqlFilters.Filters = append(sqlFilters.Filters, filter)
		} else {
			controllerFilters.Filters = append(controllerFilters.Filters, filter)
		}
	}
	return sqlFilters, controllerFilters
}
