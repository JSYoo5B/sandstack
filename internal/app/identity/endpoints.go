package identity

import (
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const clientErrorSuffix = " The server could not comply with the request since it is either malformed or " +
	"otherwise incorrect. The client is assumed to be in error."

var (
	EndpointListFilters = []string{"interface", "service_id", "region_id"}

	endpointColumns = catalogColumns{
		names: []string{"id", "interface", "region_id", "service_id", "url", "legacy_endpoint_id", "enabled"},
		lengths: map[string]int{
			"id": 64, "interface": 8, "region_id": 255, "service_id": 64, "legacy_endpoint_id": 64,
		},
	}
)

func (s *Service) ListEndpoints(
	token string, filters ListFilters, limit string,
) ([]domain.Endpoint, ListPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{
		Action: "identity:list_endpoints", Filters: filters.Policy,
	}); err != nil {
		return nil, ListPage{}, err
	}
	return sqlLimitPage(filterRecords(s.resources.ListEndpoints(), filters, endpointColumns, EndpointTarget), limit, len(filters.Filters) > 0)
}

func (s *Service) GetEndpoint(token, endpointID string) (domain.Endpoint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:get_endpoint"}); err != nil {
		return domain.Endpoint{}, err
	}
	return s.endpoint(endpointID)
}

func (s *Service) CreateEndpoint(token string, body map[string]any) (domain.Endpoint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:create_endpoint"}); err != nil {
		return domain.Endpoint{}, err
	}
	if body == nil {
		return domain.Endpoint{}, ErrUnexpected
	}
	url, _ := body["url"].(string)
	if _, err := domain.FormatEndpointURL(url, endpointURLCheck, nil); err != nil {
		return domain.Endpoint{}, ValidationError{
			Message: "Cannot create an endpoint with an invalid URL: " + url + ".",
		}
	}
	id, err := s.newResourceID()
	if err != nil {
		return domain.Endpoint{}, err
	}
	body = normalizedKeys(body)
	if err := s.resolveEndpointRegion(body); err != nil {
		return domain.Endpoint{}, err
	}
	if err := s.requireEndpointReferences(body); err != nil {
		return domain.Endpoint{}, err
	}
	endpoint := domain.Endpoint{ID: id, Enabled: true, Extra: domain.Attributes{}}
	for key, value := range body {
		applyEndpointAttribute(&endpoint, key, value)
	}
	if !s.resources.CreateEndpoint(endpoint) {
		return domain.Endpoint{}, ErrUnexpected
	}
	return s.endpoint(id)
}

func (s *Service) UpdateEndpoint(token, endpointID string, body map[string]any) (domain.Endpoint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:update_endpoint"}); err != nil {
		return domain.Endpoint{}, err
	}
	if err := requireMatchingID(body, endpointID); err != nil {
		return domain.Endpoint{}, err
	}
	if err := s.resolveEndpointRegion(body); err != nil {
		return domain.Endpoint{}, err
	}
	if err := s.requireEndpointReferences(body); err != nil {
		return domain.Endpoint{}, err
	}
	endpoint, err := s.endpoint(endpointID)
	if err != nil {
		return domain.Endpoint{}, err
	}
	for key, value := range body {
		applyEndpointAttribute(&endpoint, key, value)
	}
	s.resources.UpdateEndpoint(endpoint)
	return s.endpoint(endpointID)
}

func (s *Service) DeleteEndpoint(token, endpointID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:delete_endpoint"}); err != nil {
		return err
	}
	if !s.resources.DeleteEndpoint(endpointID) {
		return NotFoundError{Kind: "endpoint", ID: endpointID}
	}
	s.resources.RemoveEndpointProjects(endpointID)
	return nil
}

func (s *Service) endpoint(endpointID string) (domain.Endpoint, error) {
	endpoint, found := s.resources.GetEndpoint(endpointID)
	if !found {
		return domain.Endpoint{}, NotFoundError{Kind: "endpoint", ID: endpointID}
	}
	return endpoint, nil
}

func (s *Service) resolveEndpointRegion(body map[string]any) error {
	region, given := body["region"].(string)
	if body["region_id"] != nil || !given {
		return nil
	}
	// Keystone creates the region as it is named here, even with an empty ID.
	// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/api/endpoints.py#L42-L68
	delete(body, "region")
	body["region_id"] = region
	if _, found := s.resources.GetRegion(region); found {
		return nil
	}
	if !s.resources.CreateRegion(domain.Region{ID: region, Extra: domain.Attributes{}}) {
		return ValidationError{Message: "Expecting to find endpoint region_id in region table." + clientErrorSuffix}
	}
	return nil
}

func (s *Service) requireEndpointReferences(body map[string]any) error {
	if regionID, given := body["region_id"].(string); given {
		if _, found := s.resources.GetRegion(regionID); !found {
			return ValidationError{
				Message: "Expecting to find endpoint region_id in region table." + clientErrorSuffix,
			}
		}
	}
	if serviceID, given := body["service_id"].(string); given {
		if _, found := s.resources.GetService(serviceID); !found {
			return ValidationError{
				Message: "Expecting to find endpoint service_id in service table." + clientErrorSuffix,
			}
		}
	}
	return nil
}

var endpointURLCheck = map[string]string{
	"tenant_id": "", "project_id": "", "user_id": "", "compute_host": "", "public_endpoint": "",
}

func applyEndpointAttribute(endpoint *domain.Endpoint, key string, value any) {
	if endpoint.Extra == nil {
		endpoint.Extra = domain.Attributes{}
	}
	switch key {
	case "id", "legacy_endpoint_id":
	case "interface":
		endpoint.Interface, _ = value.(string)
	case "region_id":
		endpoint.RegionID = nil
		if regionID, given := value.(string); given {
			endpoint.RegionID = &regionID
		}
	case "service_id":
		endpoint.ServiceID, _ = value.(string)
	case "url":
		endpoint.URL, _ = value.(string)
		endpoint.HostRelative = false
	case "enabled":
		endpoint.Enabled, _ = value.(bool)
	default:
		endpoint.Extra[key] = value
	}
}

func EndpointTarget(endpoint domain.Endpoint) map[string]any {
	target := attributes(endpoint.Extra)
	target["id"] = endpoint.ID
	target["interface"] = endpoint.Interface
	target["region_id"] = stringOrNil(endpoint.RegionID)
	target["service_id"] = endpoint.ServiceID
	target["url"] = endpoint.URL
	target["enabled"] = endpoint.Enabled
	return target
}
