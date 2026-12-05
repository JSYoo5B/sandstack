package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var (
	EndpointGroupListFilters = []string{"name"}
	EndpointGroupFilterKeys  = []string{"service_id", "region_id", "interface"}

	endpointGroupColumns = catalogColumns{
		names:   []string{"id", "name", "description", "filters"},
		lengths: map[string]int{"id": 64, "name": 255},
	}
)

func (s *Service) ListProjectEndpoints(token, projectID string) ([]domain.Endpoint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:list_endpoints_for_project"}); err != nil {
		return nil, err
	}
	if _, err := s.catalogProject(projectID); err != nil {
		return nil, err
	}
	return s.projectEndpoints(projectID), nil
}

func (s *Service) CheckProjectEndpoint(token, projectID, endpointID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.requireProjectEndpoint(token, "identity:check_endpoint_in_project", projectID, endpointID); err != nil {
		return err
	}
	association := domain.ProjectEndpoint{ProjectID: projectID, EndpointID: endpointID}
	if !slices.Contains(s.resources.ListProjectEndpoints(), association) {
		return projectEndpointMissing(association)
	}
	return nil
}

func (s *Service) AddProjectEndpoint(token, projectID, endpointID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.requireProjectEndpoint(token, "identity:add_endpoint_to_project", projectID, endpointID); err != nil {
		return err
	}
	if !s.resources.AddProjectEndpoint(domain.ProjectEndpoint{ProjectID: projectID, EndpointID: endpointID}) {
		return ConflictError{Kind: "project_endpoint", Details: "Duplicate entry"}
	}
	return nil
}

func (s *Service) RemoveProjectEndpoint(token, projectID, endpointID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:remove_endpoint_from_project"}); err != nil {
		return err
	}
	association := domain.ProjectEndpoint{ProjectID: projectID, EndpointID: endpointID}
	if !s.resources.RemoveProjectEndpoint(association) {
		return projectEndpointMissing(association)
	}
	return nil
}

func (s *Service) ListEndpointProjects(token, endpointID string) ([]domain.ProjectRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:list_projects_for_endpoint"}); err != nil {
		return nil, err
	}
	if _, err := s.endpoint(endpointID); err != nil {
		return nil, err
	}
	projects := []domain.ProjectRecord{}
	for _, association := range s.resources.ListProjectEndpoints() {
		if association.EndpointID != endpointID {
			continue
		}
		project, err := s.catalogProject(association.ProjectID)
		if err != nil {
			return nil, err
		}
		projects = append(projects, project)
	}
	return projects, nil
}

func (s *Service) ListEndpointGroups(token string, filters ListFilters) ([]domain.EndpointGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{
		Action: "identity:list_endpoint_groups", Filters: filters.Policy,
	}); err != nil {
		return nil, err
	}
	return filterRecords(s.resources.ListEndpointGroups(), filters, endpointGroupColumns, EndpointGroupTarget), nil
}

func (s *Service) GetEndpointGroup(token, groupID string) (domain.EndpointGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:get_endpoint_group"}); err != nil {
		return domain.EndpointGroup{}, err
	}
	return s.endpointGroup(groupID)
}

func (s *Service) CreateEndpointGroup(token string, body map[string]any) (domain.EndpointGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:create_endpoint_group"}); err != nil {
		return domain.EndpointGroup{}, err
	}
	if filters, _ := body["filters"].(map[string]any); len(filters) == 0 {
		return domain.EndpointGroup{}, ValidationError{Message: "filters field is required and cannot be empty"}
	}
	if err := requireEndpointGroupFilters(body); err != nil {
		return domain.EndpointGroup{}, err
	}
	id, err := s.newResourceID()
	if err != nil {
		return domain.EndpointGroup{}, err
	}
	group := domain.EndpointGroup{ID: id}
	for key, value := range body {
		applyEndpointGroupAttribute(&group, key, value)
	}
	if !s.resources.CreateEndpointGroup(group) {
		return domain.EndpointGroup{}, ErrUnexpected
	}
	return s.endpointGroup(id)
}

func (s *Service) UpdateEndpointGroup(token, groupID string, body map[string]any) (domain.EndpointGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:update_endpoint_group"}); err != nil {
		return domain.EndpointGroup{}, err
	}
	if err := requireEndpointGroupFilters(body); err != nil {
		return domain.EndpointGroup{}, err
	}
	group, err := s.endpointGroup(groupID)
	if err != nil {
		return domain.EndpointGroup{}, err
	}
	for key, value := range body {
		applyEndpointGroupAttribute(&group, key, value)
	}
	s.resources.UpdateEndpointGroup(group)
	return s.endpointGroup(groupID)
}

func (s *Service) DeleteEndpointGroup(token, groupID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:delete_endpoint_group"}); err != nil {
		return err
	}
	if !s.resources.DeleteEndpointGroup(groupID) {
		return endpointGroupMissing(groupID)
	}
	return nil
}

func (s *Service) ListEndpointGroupEndpoints(token, groupID string) ([]domain.Endpoint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{
		Action: "identity:list_endpoints_associated_with_endpoint_group",
	}); err != nil {
		return nil, err
	}
	group, err := s.endpointGroup(groupID)
	if err != nil {
		return nil, err
	}
	return s.endpointGroupEndpoints(group), nil
}

func (s *Service) ListEndpointGroupProjects(token, groupID string) ([]domain.ProjectRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{
		Action: "identity:list_projects_associated_with_endpoint_group",
	}); err != nil {
		return nil, err
	}
	projects := []domain.ProjectRecord{}
	for _, association := range s.resources.ListProjectEndpointGroups() {
		if association.EndpointGroupID != groupID {
			continue
		}
		project, err := s.catalogProject(association.ProjectID)
		if err != nil {
			return nil, err
		}
		projects = append(projects, project)
	}
	return projects, nil
}

func (s *Service) ListProjectEndpointGroups(token, projectID string) ([]domain.EndpointGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:list_endpoint_groups_for_project"}); err != nil {
		return nil, err
	}
	if _, err := s.catalogProject(projectID); err != nil {
		return nil, err
	}
	return s.projectEndpointGroups(projectID), nil
}

func (s *Service) GetProjectEndpointGroup(token, groupID, projectID string) (domain.ProjectEndpointGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	association := domain.ProjectEndpointGroup{ProjectID: projectID, EndpointGroupID: groupID}
	if err := s.requireProjectEndpointGroup(token, "identity:get_endpoint_group_in_project", association); err != nil {
		return domain.ProjectEndpointGroup{}, err
	}
	if !slices.Contains(s.resources.ListProjectEndpointGroups(), association) {
		return domain.ProjectEndpointGroup{}, projectEndpointGroupMissing
	}
	return association, nil
}

func (s *Service) AddProjectEndpointGroup(token, groupID, projectID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	association := domain.ProjectEndpointGroup{ProjectID: projectID, EndpointGroupID: groupID}
	if err := s.requireProjectEndpointGroup(token, "identity:add_endpoint_group_to_project", association); err != nil {
		return err
	}
	if !s.resources.AddProjectEndpointGroup(association) {
		return ConflictError{Kind: "project_endpoint_group", Details: "Duplicate entry"}
	}
	return nil
}

func (s *Service) RemoveProjectEndpointGroup(token, groupID, projectID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	association := domain.ProjectEndpointGroup{ProjectID: projectID, EndpointGroupID: groupID}
	err := s.requireProjectEndpointGroup(token, "identity:remove_endpoint_group_from_project", association)
	if err != nil {
		return err
	}
	if !s.resources.RemoveProjectEndpointGroup(association) {
		return projectEndpointGroupMissing
	}
	return nil
}

func (s *Service) requireProjectEndpoint(token, action, projectID, endpointID string) error {
	if err := s.enforceToken(token, PolicyRequest{Action: action}); err != nil {
		return err
	}
	if _, err := s.endpoint(endpointID); err != nil {
		return err
	}
	_, err := s.catalogProject(projectID)
	return err
}

func (s *Service) requireProjectEndpointGroup(token, action string, association domain.ProjectEndpointGroup) error {
	if err := s.enforceToken(token, PolicyRequest{Action: action}); err != nil {
		return err
	}
	if _, err := s.catalogProject(association.ProjectID); err != nil {
		return err
	}
	_, err := s.endpointGroup(association.EndpointGroupID)
	return err
}

func (s *Service) projectEndpoints(projectID string) []domain.Endpoint {
	endpoints := []domain.Endpoint{}
	seen := map[string]bool{}
	for _, association := range s.resources.ListProjectEndpoints() {
		if association.ProjectID != projectID || seen[association.EndpointID] {
			continue
		}
		if endpoint, found := s.resources.GetEndpoint(association.EndpointID); found {
			seen[endpoint.ID] = true
			endpoints = append(endpoints, endpoint)
		}
	}
	for _, group := range s.projectEndpointGroups(projectID) {
		for _, endpoint := range s.endpointGroupEndpoints(group) {
			if !seen[endpoint.ID] {
				seen[endpoint.ID] = true
				endpoints = append(endpoints, endpoint)
			}
		}
	}
	return endpoints
}

func (s *Service) projectEndpointGroups(projectID string) []domain.EndpointGroup {
	groups := []domain.EndpointGroup{}
	for _, association := range s.resources.ListProjectEndpointGroups() {
		if association.ProjectID != projectID {
			continue
		}
		group, found := s.resources.GetEndpointGroup(association.EndpointGroupID)
		if !found {
			return []domain.EndpointGroup{}
		}
		groups = append(groups, group)
	}
	return groups
}

func (s *Service) endpointGroupEndpoints(group domain.EndpointGroup) []domain.Endpoint {
	endpoints := []domain.Endpoint{}
	for _, endpoint := range s.resources.ListEndpoints() {
		target := EndpointTarget(endpoint)
		matched := true
		for key, value := range group.Filters {
			if !sameFilterValue(target[key], value) {
				matched = false
				break
			}
		}
		if matched {
			endpoints = append(endpoints, endpoint)
		}
	}
	return endpoints
}

func (s *Service) filterCatalog(catalog []domain.CatalogService, projectID string) []domain.CatalogService {
	if projectID == "" {
		return catalog
	}
	allowed := map[string]bool{}
	for _, endpoint := range s.projectEndpoints(projectID) {
		allowed[endpoint.ID] = endpoint.Enabled
	}
	if len(allowed) == 0 {
		return catalog
	}
	filtered := []domain.CatalogService{}
	for _, service := range catalog {
		service.Endpoints = slices.DeleteFunc(service.Endpoints, func(endpoint domain.Endpoint) bool {
			return !allowed[endpoint.ID]
		})
		if len(service.Endpoints) > 0 {
			filtered = append(filtered, service)
		}
	}
	return filtered
}

func (s *Service) catalogProject(projectID string) (domain.ProjectRecord, error) {
	project, found := s.resources.GetProject(projectID)
	if !found {
		return domain.ProjectRecord{}, NotFoundError{Kind: "project", ID: projectID}
	}
	return project, nil
}

func (s *Service) endpointGroup(groupID string) (domain.EndpointGroup, error) {
	group, found := s.resources.GetEndpointGroup(groupID)
	if !found {
		return domain.EndpointGroup{}, endpointGroupMissing(groupID)
	}
	return group, nil
}

var projectEndpointGroupMissing = MissingError{Message: "Endpoint Group Project Association not found"}

func projectEndpointMissing(association domain.ProjectEndpoint) error {
	return MissingError{
		Message: "Endpoint " + association.EndpointID + " not found in project " + association.ProjectID,
	}
}

func endpointGroupMissing(groupID string) error {
	return NotFoundError{Kind: "Endpoint Group", ID: groupID}
}

func requireEndpointGroupFilters(body map[string]any) error {
	filters, _ := body["filters"].(map[string]any)
	for key := range filters {
		if !slices.Contains(EndpointGroupFilterKeys, key) {
			return ValidationError{
				Message: "Expecting to find service_id or region_id or interface in endpoint_group." + clientErrorSuffix,
			}
		}
	}
	return nil
}

func sameFilterValue(endpointValue, filterValue any) bool {
	left, leftText := endpointValue.(string)
	right, rightText := filterValue.(string)
	if leftText || rightText {
		return leftText && rightText && left == right
	}
	return endpointValue == nil && filterValue == nil
}

func applyEndpointGroupAttribute(group *domain.EndpointGroup, key string, value any) {
	switch key {
	case "name":
		group.Name, _ = value.(string)
	case "description":
		if text, ok := value.(string); ok {
			group.Description = &text
		} else {
			group.Description = nil
		}
	case "filters":
		filters, _ := value.(map[string]any)
		group.Filters = domain.Attributes(filters).Clone()
	}
}

func EndpointGroupTarget(group domain.EndpointGroup) map[string]any {
	filters := attributes(group.Filters)
	return map[string]any{
		"id":          group.ID,
		"name":        group.Name,
		"description": stringOrNil(group.Description),
		"filters":     filters,
	}
}
