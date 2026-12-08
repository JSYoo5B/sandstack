package identity

import domain "github.com/JSYoo5B/sandstack/internal/domain/identity"

const DefaultRelayStatePrefix = "ss:mem:"

var ServiceProviderListFilters = []string{"id", "enabled"}

var serviceProviderColumns = catalogColumns{
	names:   []string{"id", "auth_url", "sp_url", "relay_state_prefix", "enabled", "description"},
	lengths: map[string]int{"id": 64, "auth_url": 256, "sp_url": 256, "relay_state_prefix": 256},
}

type ServiceProviderPage struct {
	ServiceProviders []domain.ServiceProvider
	Truncated        bool
}

func (s *Service) CreateServiceProvider(
	token, id string, body map[string]any,
) (domain.ServiceProvider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:create_service_provider"}); err != nil {
		return domain.ServiceProvider{}, err
	}
	record := domain.ServiceProvider{ID: id, RelayStatePrefix: DefaultRelayStatePrefix}
	if err := applyServiceProvider(&record, body); err != nil {
		return domain.ServiceProvider{}, err
	}
	if !s.resources.CreateServiceProvider(record) {
		return domain.ServiceProvider{}, ConflictError{Kind: "service_provider", Details: "Duplicate entry"}
	}
	return record.Clone(), nil
}

func (s *Service) GetServiceProvider(token, id string) (domain.ServiceProvider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:get_service_provider"}); err != nil {
		return domain.ServiceProvider{}, err
	}
	return s.serviceProvider(id)
}

func (s *Service) UpdateServiceProvider(
	token, id string, body map[string]any,
) (domain.ServiceProvider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:update_service_provider"}); err != nil {
		return domain.ServiceProvider{}, err
	}
	record, err := s.serviceProvider(id)
	if err != nil {
		return domain.ServiceProvider{}, err
	}
	if err := applyServiceProvider(&record, body); err != nil {
		return domain.ServiceProvider{}, err
	}
	if !s.resources.UpdateServiceProvider(record) {
		return domain.ServiceProvider{}, serviceProviderMissing(id)
	}
	return record.Clone(), nil
}

func (s *Service) DeleteServiceProvider(token, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:delete_service_provider"}); err != nil {
		return err
	}
	if !s.resources.DeleteServiceProvider(id) {
		return serviceProviderMissing(id)
	}
	return nil
}

func (s *Service) ListServiceProviders(token string, filters ListFilters) ([]domain.ServiceProvider, error) {
	page, err := s.ListServiceProvidersPage(token, filters, nil)
	return page.ServiceProviders, err
}

func (s *Service) ListServiceProvidersPage(
	token string, filters ListFilters, limit *int,
) (ServiceProviderPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{
		Action: "identity:list_service_providers", Filters: filters.Policy,
	}); err != nil {
		return ServiceProviderPage{}, err
	}
	if limit != nil && *limit < 0 {
		return ServiceProviderPage{}, ErrUnexpected
	}
	records, err := filterFederationRecords(
		s.resources.ListServiceProviders(), filters, serviceProviderColumns, ServiceProviderTarget,
	)
	if err != nil {
		return ServiceProviderPage{}, err
	}
	page := ServiceProviderPage{ServiceProviders: records}
	if limit != nil && len(records) > *limit {
		page.ServiceProviders = records[:*limit]
		page.Truncated = true
	}
	return page, nil
}

// EnabledServiceProviders is a live endpoint projection, independent of the
// caller's ability to administer the stored federation configuration.
func (s *Service) EnabledServiceProviders() []domain.ServiceProviderReference {
	s.mu.Lock()
	defer s.mu.Unlock()
	references := []domain.ServiceProviderReference{}
	for _, record := range s.resources.ListServiceProviders() {
		if record.Enabled {
			references = append(references, domain.ServiceProviderReference{
				ID: record.ID, AuthURL: record.AuthURL, SPURL: record.SPURL,
			})
		}
	}
	return references
}

func (s *Service) serviceProvider(id string) (domain.ServiceProvider, error) {
	record, found := s.resources.GetServiceProvider(id)
	if !found {
		return domain.ServiceProvider{}, serviceProviderMissing(id)
	}
	return record, nil
}

func applyServiceProvider(record *domain.ServiceProvider, body map[string]any) error {
	if value, present := body["auth_url"]; present {
		record.AuthURL, _ = value.(string)
	}
	if value, present := body["sp_url"]; present {
		record.SPURL, _ = value.(string)
	}
	if value, present := body["description"]; present {
		record.Description = limitString(value)
	}
	relay, relayPresent := body["relay_state_prefix"]
	if value, ok := relay.(string); relayPresent && ok {
		record.RelayStatePrefix = value
	}
	// Explicit relay strings are checked during model construction, before the
	// later Boolean/not-null bindings can fail at SQL flush.
	if err := validateFederationColumn("relay_state_prefix", record.RelayStatePrefix, 256); err != nil {
		return err
	}
	if err := validateFederationColumn("id", record.ID, 64); err != nil {
		return err
	}
	if err := validateFederationColumn("auth_url", record.AuthURL, 256); err != nil {
		return err
	}
	if err := validateFederationColumn("sp_url", record.SPURL, 256); err != nil {
		return err
	}
	if relayPresent && relay == nil {
		return ErrUnexpected
	}
	if value, present := body["enabled"]; present {
		enabled, valid := value.(bool)
		if !valid {
			return ErrUnexpected
		}
		record.Enabled = enabled
	}
	return nil
}

func ServiceProviderTarget(record domain.ServiceProvider) map[string]any {
	return map[string]any{
		"id": record.ID, "enabled": record.Enabled, "auth_url": record.AuthURL, "sp_url": record.SPURL,
		"relay_state_prefix": record.RelayStatePrefix, "description": record.Description,
	}
}

func serviceProviderMissing(id string) error { return NotFoundError{Kind: "Service Provider", ID: id} }
