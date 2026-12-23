package identity

import (
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var (
	ServiceListFilters = []string{"type", "name"}

	serviceColumns = catalogColumns{
		names:   []string{"id", "type", "enabled"},
		lengths: map[string]int{"id": 64, "type": 255},
	}
)

func (s *Service) ListServices(
	token string, filters ListFilters, limit string,
) ([]domain.Service, ListPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:list_services", Filters: filters.Policy}); err != nil {
		return nil, ListPage{}, err
	}
	return sqlLimitPage(filterRecords(s.resources.ListServices(), filters, serviceColumns, ServiceTarget), limit, len(filters.Filters) > 0)
}

func (s *Service) GetService(token, serviceID string) (domain.Service, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:get_service"}); err != nil {
		return domain.Service{}, err
	}
	return s.service(serviceID)
}

func (s *Service) CreateService(token string, body map[string]any) (domain.Service, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:create_service"}); err != nil {
		return domain.Service{}, err
	}
	if body == nil {
		return domain.Service{}, ErrUnexpected
	}
	id, err := s.newResourceID()
	if err != nil {
		return domain.Service{}, err
	}
	service := domain.Service{ID: id, Enabled: true, Extra: domain.Attributes{"name": ""}}
	for key, value := range normalizedKeys(body) {
		applyServiceAttribute(&service, key, value)
	}
	if !s.resources.CreateService(service) {
		return domain.Service{}, ErrUnexpected
	}
	return s.service(id)
}

func (s *Service) UpdateService(token, serviceID string, body map[string]any) (domain.Service, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:update_service"}); err != nil {
		return domain.Service{}, err
	}
	if err := requireMatchingID(body, serviceID); err != nil {
		return domain.Service{}, err
	}
	service, err := s.service(serviceID)
	if err != nil {
		return domain.Service{}, err
	}
	for key, value := range body {
		applyServiceAttribute(&service, key, value)
	}
	s.resources.UpdateService(service)
	return s.service(serviceID)
}

func (s *Service) DeleteService(token, serviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:delete_service"}); err != nil {
		return err
	}
	for _, limit := range s.resources.ListRegisteredLimits() {
		if limit.ServiceID == serviceID {
			return ErrUnexpected
		}
	}
	if !s.resources.DeleteService(serviceID) {
		return NotFoundError{Kind: "service", ID: serviceID}
	}
	return nil
}

func (s *Service) service(serviceID string) (domain.Service, error) {
	service, found := s.resources.GetService(serviceID)
	if !found {
		return domain.Service{}, NotFoundError{Kind: "service", ID: serviceID}
	}
	return service, nil
}

func applyServiceAttribute(service *domain.Service, key string, value any) {
	if service.Extra == nil {
		service.Extra = domain.Attributes{}
	}
	switch key {
	case "id":
	case "type":
		service.Type, _ = value.(string)
	case "enabled":
		service.Enabled, _ = value.(bool)
	default:
		service.Extra[key] = value
	}
}

func ServiceTarget(service domain.Service) map[string]any {
	target := attributes(service.Extra)
	target["id"] = service.ID
	target["type"] = service.Type
	target["enabled"] = service.Enabled
	return target
}
