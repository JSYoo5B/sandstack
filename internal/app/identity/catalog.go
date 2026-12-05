package identity

import (
	"fmt"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type MissingError struct {
	Message string
}

func (e MissingError) Error() string {
	return e.Message
}

func (e MissingError) Is(target error) bool {
	return target == ErrNotFound
}

type catalogColumns struct {
	names   []string
	lengths map[string]int
}

func (s *Service) TokenCatalog(token string) ([]domain.CatalogService, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return nil, err
	}
	if current.project == nil {
		return nil, ErrProjectScopeRequired
	}
	return s.catalogFor(current.user.ID, current.project.ID), nil
}

func (s *Service) Catalog(userID, projectID string) []domain.CatalogService {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.catalogFor(userID, projectID)
}

func (s *Service) catalogFor(userID, projectID string) []domain.CatalogService {
	values := map[string]string{"user_id": userID, "public_endpoint": "None"}
	var optional []string
	if projectID != "" {
		values["tenant_id"], values["project_id"] = projectID, projectID
	} else {
		optional = []string{"tenant_id", "project_id"}
	}
	endpoints := s.resources.ListEndpoints()
	catalog := []domain.CatalogService{}
	for _, service := range s.resources.ListServices() {
		if !service.Enabled {
			continue
		}
		entry := domain.CatalogService{
			ID: service.ID, Type: service.Type, Name: service.Name(), Endpoints: []domain.Endpoint{},
		}
		for _, endpoint := range endpoints {
			if endpoint.ServiceID != service.ID || !endpoint.Enabled {
				continue
			}
			url, err := domain.FormatEndpointURL(endpoint.URL, values, optional)
			if err != nil || url == "" {
				continue
			}
			endpoint.URL = url
			entry.Endpoints = append(entry.Endpoints, endpoint)
		}
		catalog = append(catalog, entry)
	}
	return s.filterCatalog(catalog, projectID)
}

func (s *Service) filterCatalog(catalog []domain.CatalogService, projectID string) []domain.CatalogService {
	return catalog
}

func (s *Service) bootstrapCatalog() error {
	if !s.resources.CreateRegion(domain.Region{ID: BootstrapRegionID, Extra: domain.Attributes{}}) {
		return fmt.Errorf("%w: region %s", ErrBootstrap, BootstrapRegionID)
	}
	for _, entry := range s.bootstrap.Catalog {
		region := entry.RegionID
		if region == "" {
			region = BootstrapRegionID
		}
		if _, found := s.resources.GetRegion(region); !found &&
			!s.resources.CreateRegion(domain.Region{ID: region, Extra: domain.Attributes{}}) {
			return fmt.Errorf("%w: region %s", ErrBootstrap, region)
		}
		url := entry.Path
		if entry.ProjectScoped {
			url += "/$(project_id)s"
		}
		created := s.resources.CreateService(domain.Service{
			ID: entry.ServiceID, Type: entry.Type, Enabled: true, Extra: domain.Attributes{"name": entry.Name},
		}) && s.resources.CreateEndpoint(domain.Endpoint{
			ID: entry.EndpointID, Interface: "public", RegionID: region, ServiceID: entry.ServiceID, URL: url,
			Enabled: true, Extra: domain.Attributes{}, HostRelative: true,
		})
		if !created {
			return fmt.Errorf("%w: catalog entry %s", ErrBootstrap, entry.Type)
		}
	}
	return nil
}

func filterRecords[T any](
	records []T, filters ListFilters, columns catalogColumns, attributes func(T) map[string]any,
) []T {
	remaining := ListFilters{Policy: filters.Policy}
	var stored []ListFilter
	for _, filter := range filters.Filters {
		if slices.Contains(columns.names, filter.Name) && filter.storageSatisfies() {
			stored = append(stored, filter)
			continue
		}
		remaining.Filters = append(remaining.Filters, filter)
	}
	matched := []T{}
	for _, record := range records {
		values := attributes(record)
		keep := true
		for _, filter := range stored {
			ok, possible := filter.matchStorage(values, columns.lengths)
			if !possible {
				return []T{}
			}
			keep = keep && ok
		}
		if keep && remaining.matchAttributes(values) {
			matched = append(matched, record)
		}
	}
	return matched
}

func requireMatchingID(body map[string]any, pathID string) error {
	if id, present := body["id"]; present && id != nil && id != pathID {
		return ValidationError{Message: "Cannot change ID"}
	}
	return nil
}

func splitExtra(body map[string]any, columns ...string) domain.Attributes {
	extra := domain.Attributes{}
	for key, value := range body {
		if !slices.Contains(columns, key) {
			extra[key] = value
		}
	}
	return extra
}
