package identity

import (
	"fmt"
	"math"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var LimitListFilters = []string{"service_id", "region_id", "resource_name", "project_id", "domain_id"}

var limitColumns = catalogColumns{
	names: []string{
		"id", "service_id", "region_id", "resource_name", "project_id", "domain_id", "resource_limit", "description",
	},
	lengths: map[string]int{
		"id": 64, "service_id": 255, "region_id": 64, "resource_name": 255, "project_id": 64, "domain_id": 64,
	},
}

type LimitPage struct {
	Limits    []domain.Limit
	Truncated bool
}

func (s *Service) GetLimitModel(token string) (domain.LimitModel, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:get_limit_model"}); err != nil {
		return domain.LimitModel{}, err
	}
	return domain.LimitModel{
		Name: "flat", Description: "Limit enforcement and validation does not take project hierarchy into consideration.",
	}, nil
}

func (s *Service) CreateLimits(token string, bodies []map[string]any) ([]domain.Limit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:create_limits"}); err != nil {
		return nil, err
	}
	if len(bodies) == 0 {
		return nil, ValidationError{Message: "Limits must not be empty."}
	}
	records := make([]domain.Limit, 0, len(bodies))
	for _, body := range bodies {
		id, err := s.newResourceID()
		if err != nil {
			return nil, err
		}
		amount, valid := registeredLimitInteger(body["resource_limit"])
		if !valid || amount < -1 || amount > math.MaxInt32 {
			return nil, ValidationError{Message: "The resource limit must be an integer between -1 and 2147483647."}
		}
		serviceID, _ := body["service_id"].(string)
		resourceName, _ := body["resource_name"].(string)
		records = append(records, domain.Limit{
			ID: id, ServiceID: serviceID, ResourceName: resourceName, ResourceLimit: amount,
			RegionID: limitString(body["region_id"]), Description: limitString(body["description"]),
			ProjectID: limitString(body["project_id"]), DomainID: limitString(body["domain_id"]),
		})
	}
	// Manager reference validation precedes all registration/uniqueness checks.
	for i := range records {
		if err := s.checkLimitReferences(&records[i]); err != nil {
			return nil, err
		}
	}
	registrations := s.resources.ListRegisteredLimits()
	existing := s.resources.ListLimits()
	for i := range records {
		resource := domain.RegisteredLimit{
			ServiceID: records[i].ServiceID, RegionID: records[i].RegionID, ResourceName: records[i].ResourceName,
		}
		for _, registration := range registrations {
			if resource.SameResource(registration) {
				records[i].RegisteredLimitID = registration.ID
				break
			}
		}
		if records[i].RegisteredLimitID == "" {
			return nil, RefusedError{Message: "Unable to create a limit that has no corresponding registered limit."}
		}
		if records[i].ProjectID == nil {
			if _, present := bodies[i]["domain_id"]; !present && records[i].DomainID == nil {
				return nil, ErrUnexpected
			}
		}
		for _, previous := range existing {
			if records[i].SameOwner(previous) {
				return nil, ConflictError{Kind: "limit", Details: "Duplicate entry"}
			}
		}
		existing = append(existing, records[i])
	}
	if !s.resources.CreateLimits(records) {
		return nil, ConflictError{Kind: "limit", Details: "Duplicate entry"}
	}
	return records, nil
}

func (s *Service) checkLimitReferences(record *domain.Limit) error {
	invalid := func(attribute string) error {
		return ValidationError{Message: fmt.Sprintf("Expecting to find %s in limit. "+
			"The server could not comply with the request since it is either malformed or otherwise "+
			"incorrect. The client is assumed to be in error.", attribute)}
	}
	if _, found := s.resources.GetService(record.ServiceID); !found {
		return invalid("service_id")
	}
	if record.RegionID != nil {
		if _, found := s.resources.GetRegion(*record.RegionID); !found {
			return invalid("region_id")
		}
	}
	if record.ProjectID != nil {
		project, found := s.resources.GetProject(*record.ProjectID)
		if !found {
			return invalid("project_id")
		}
		if project.IsDomain {
			record.DomainID = record.ProjectID
			record.ProjectID = nil
		}
	}
	if record.DomainID != nil {
		if _, found := s.resources.GetDomain(*record.DomainID); !found {
			return invalid("domain_id")
		}
	}
	return nil
}

func (s *Service) ListLimits(token string, filters ListFilters) ([]domain.Limit, error) {
	page, err := s.ListLimitsPage(token, filters, nil)
	return page.Limits, err
}

func (s *Service) ListLimitsPage(token string, filters ListFilters, limit *int) (LimitPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.session(token)
	if err != nil {
		return LimitPage{}, err
	}
	if err := s.enforce(current, PolicyRequest{Action: "identity:list_limits", Filters: filters.Policy}); err != nil {
		return LimitPage{}, err
	}
	superuser := current.record.System || current.hasRole("admin") || current.hasRole("service")
	if !superuser && current.domain == nil {
		if current.project == nil {
			return LimitPage{Limits: []domain.Limit{}}, nil
		}
		filters = filters.with(ListFilter{
			Name: "project_id", Value: current.project.ID, Comparator: comparatorEquals, CaseSensitive: true,
		})
	}
	records := filterRecords(s.resources.ListLimits(), filters, limitColumns, LimitTarget)
	page := LimitPage{Limits: records}
	if limit != nil && *limit < 0 {
		if *limit != -1 || len(filters.Filters) > 0 {
			return LimitPage{}, ErrUnexpected
		}
		page.Limits, page.Truncated = []domain.Limit{}, true
	} else if limit != nil && len(records) > *limit {
		page.Limits = records[:*limit]
		page.Truncated = true
	}
	if !superuser && current.domain != nil {
		visible := make([]domain.Limit, 0, len(page.Limits))
		for _, record := range page.Limits {
			if record.ProjectID != nil {
				project, exists := s.resources.GetProject(*record.ProjectID)
				if exists && !project.IsDomain && project.DomainID == current.domain.ID {
					visible = append(visible, record)
				}
			} else if record.DomainID != nil && *record.DomainID == current.domain.ID {
				visible = append(visible, record)
			}
		}
		page.Limits = visible
	}
	return page, nil
}

func (s *Service) GetLimit(token, id string) (domain.Limit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.session(token)
	if err != nil {
		return domain.Limit{}, err
	}
	record, found := s.resources.GetLimit(id)
	target := map[string]any{}
	if found {
		attributes := LimitTarget(record)
		if record.ProjectID != nil {
			if project, exists := s.resources.GetProject(*record.ProjectID); exists {
				attributes["project"] = ProjectTarget(project)
			}
		} else if record.DomainID != nil {
			if owner, exists := s.resources.GetDomain(*record.DomainID); exists {
				attributes["domain"] = DomainTarget(owner)
			}
		}
		target["limit"] = attributes
	}
	if err := s.enforce(current, PolicyRequest{Action: "identity:get_limit", Target: target}); err != nil {
		return domain.Limit{}, err
	}
	if !found {
		return domain.Limit{}, limitMissing(id)
	}
	return record, nil
}

func (s *Service) UpdateLimit(token, id string, body map[string]any) (domain.Limit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, err := s.authorizeExistingLimit(token, id, "identity:update_limit")
	if err != nil {
		return domain.Limit{}, err
	}
	if value, present := body["resource_limit"]; present {
		amount, valid := registeredLimitInteger(value)
		if !valid || amount < -1 || amount > math.MaxInt32 {
			return domain.Limit{}, ValidationError{Message: "The resource limit must be an integer between -1 and 2147483647."}
		}
		if amount != 0 {
			record.ResourceLimit = amount
		}
	}
	if description, ok := body["description"].(string); ok && description != "" {
		record.Description = &description
	}
	s.resources.UpdateLimit(record)
	return record, nil
}

func (s *Service) DeleteLimit(token, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.authorizeExistingLimit(token, id, "identity:delete_limit"); err != nil {
		return err
	}
	s.resources.DeleteLimit(id)
	return nil
}

func (s *Service) authorizeExistingLimit(token, id, action string) (domain.Limit, error) {
	current, err := s.session(token)
	if err != nil {
		return domain.Limit{}, err
	}
	record, found := s.resources.GetLimit(id)
	if !found {
		return domain.Limit{}, limitMissing(id)
	}
	return record, s.enforce(current, PolicyRequest{Action: action})
}

func limitMissing(id string) error {
	return MissingError{Message: "Could not find limit for " + id + "."}
}

func limitString(value any) *string {
	text, ok := value.(string)
	if !ok {
		return nil
	}
	return &text
}

func LimitTarget(record domain.Limit) map[string]any {
	target := RegisteredLimitTarget(domain.RegisteredLimit{
		ID: record.ID, ServiceID: record.ServiceID, RegionID: record.RegionID,
		ResourceName: record.ResourceName, Description: record.Description,
	})
	delete(target, "default_limit")
	target["resource_limit"] = record.ResourceLimit
	for key, pointer := range map[string]*string{"project_id": record.ProjectID, "domain_id": record.DomainID} {
		if pointer == nil {
			target[key] = nil
		} else {
			target[key] = *pointer
		}
	}
	return target
}
