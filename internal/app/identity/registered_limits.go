package identity

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var RegisteredLimitListFilters = []string{"service_id", "region_id", "resource_name"}

var registeredLimitColumns = catalogColumns{
	names:   []string{"id", "service_id", "region_id", "resource_name", "default_limit", "description"},
	lengths: map[string]int{"id": 64, "service_id": 255, "region_id": 64, "resource_name": 255},
}

func (s *Service) CreateRegisteredLimits(token string, bodies []map[string]any) ([]domain.RegisteredLimit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:create_registered_limits"}); err != nil {
		return nil, err
	}
	if len(bodies) == 0 {
		return nil, ValidationError{Message: "Registered limits must not be empty."}
	}
	records := make([]domain.RegisteredLimit, 0, len(bodies))
	for _, body := range bodies {
		id, err := s.newResourceID()
		if err != nil {
			return nil, err
		}
		record := domain.RegisteredLimit{ID: id}
		if err := applyRegisteredLimit(&record, body); err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	// Native manager checks all references before entering the SQL transaction.
	for _, record := range records {
		if err := s.checkRegisteredLimitReferences(record.ServiceID, record.RegionID); err != nil {
			return nil, err
		}
	}
	if !s.resources.CreateRegisteredLimits(records) {
		return nil, registeredLimitConflict()
	}
	return records, nil
}

func (s *Service) ListRegisteredLimits(token string, filters ListFilters) ([]domain.RegisteredLimit, error) {
	page, err := s.ListRegisteredLimitsPage(token, filters, nil)
	return page.RegisteredLimits, err
}

type RegisteredLimitPage struct {
	RegisteredLimits []domain.RegisteredLimit
	Truncated        bool
}

func (s *Service) ListRegisteredLimitsPage(token string, filters ListFilters, limit *int) (RegisteredLimitPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:list_registered_limits", Filters: filters.Policy}); err != nil {
		return RegisteredLimitPage{}, err
	}
	if limit != nil && *limit < 0 && (*limit != -1 || len(filters.Filters) > 0) {
		return RegisteredLimitPage{}, ErrUnexpected
	}
	records := filterRecords(s.resources.ListRegisteredLimits(), filters, registeredLimitColumns, RegisteredLimitTarget)
	page := RegisteredLimitPage{RegisteredLimits: records}
	if limit != nil && *limit < 0 {
		page.RegisteredLimits, page.Truncated = []domain.RegisteredLimit{}, true
	} else if limit != nil && len(records) > *limit {
		page.RegisteredLimits = records[:*limit]
		page.Truncated = true
	}
	return page, nil
}

func (s *Service) GetRegisteredLimit(token, id string) (domain.RegisteredLimit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:get_registered_limit"}); err != nil {
		return domain.RegisteredLimit{}, err
	}
	return s.registeredLimit(id)
}

func (s *Service) UpdateRegisteredLimit(token, id string, body map[string]any) (domain.RegisteredLimit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:update_registered_limit"}); err != nil {
		return domain.RegisteredLimit{}, err
	}
	serviceID, _ := body["service_id"].(string)
	var regionID *string
	if region, ok := body["region_id"].(string); ok {
		regionID = &region
	}
	if err := s.checkRegisteredLimitReferences(serviceID, regionID); err != nil {
		return domain.RegisteredLimit{}, err
	}
	record, err := s.registeredLimit(id)
	if err != nil {
		return domain.RegisteredLimit{}, err
	}
	if s.registeredLimitInUse(id) {
		return domain.RegisteredLimit{}, registeredLimitInUse(id)
	}
	if err := applyRegisteredLimit(&record, body); err != nil {
		return domain.RegisteredLimit{}, err
	}
	_, regionPresent := body["region_id"]
	resourceName, _ := body["resource_name"].(string)
	if serviceID != "" || regionPresent || resourceName != "" {
		// The pinned SQL check intentionally includes the current record.
		for _, existing := range s.resources.ListRegisteredLimits() {
			if record.SameResource(existing) {
				return domain.RegisteredLimit{}, registeredLimitConflict()
			}
		}
	}
	if !s.resources.UpdateRegisteredLimit(record) {
		return domain.RegisteredLimit{}, registeredLimitConflict()
	}
	return record, nil
}

func (s *Service) DeleteRegisteredLimit(token, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:delete_registered_limit"}); err != nil {
		return err
	}
	if _, err := s.registeredLimit(id); err != nil {
		return err
	}
	if s.registeredLimitInUse(id) {
		return registeredLimitInUse(id)
	}
	if !s.resources.DeleteRegisteredLimit(id) {
		return registeredLimitMissing(id)
	}
	return nil
}

func (s *Service) registeredLimitInUse(id string) bool {
	for _, limit := range s.resources.ListLimits() {
		if limit.RegisteredLimitID == id {
			return true
		}
	}
	return false
}

func registeredLimitInUse(id string) error {
	return RefusedError{Message: "Unable to update or delete registered limit " + id +
		" because there are project limits associated with it."}
}

func (s *Service) registeredLimit(id string) (domain.RegisteredLimit, error) {
	ref, found := s.resources.GetRegisteredLimit(id)
	if !found {
		return domain.RegisteredLimit{}, registeredLimitMissing(id)
	}
	return ref, nil
}

func registeredLimitMissing(id string) error {
	return MissingError{Message: "Could not find registered limit for " + id + "."}
}

func registeredLimitConflict() error {
	return ConflictError{Kind: "registered_limit", Details: "Duplicate entry"}
}

func (s *Service) checkRegisteredLimitReferences(serviceID string, regionID *string) error {
	invalid := func(attribute string) error {
		return ValidationError{Message: fmt.Sprintf("Expecting to find %s in registered_limit. "+
			"The server could not comply with the request since it is either malformed or otherwise "+
			"incorrect. The client is assumed to be in error.", attribute)}
	}
	if serviceID != "" {
		if _, found := s.resources.GetService(serviceID); !found {
			return invalid("service_id")
		}
	}
	if regionID != nil {
		if _, found := s.resources.GetRegion(*regionID); !found {
			return invalid("region_id")
		}
	}
	return nil
}

func applyRegisteredLimit(record *domain.RegisteredLimit, body map[string]any) error {
	for key, value := range body {
		switch key {
		case "service_id":
			record.ServiceID, _ = value.(string)
		case "resource_name":
			record.ResourceName, _ = value.(string)
		case "region_id", "description":
			var pointer *string
			if text, ok := value.(string); ok {
				pointer = &text
			}
			if key == "region_id" {
				record.RegionID = pointer
			} else {
				record.Description = pointer
			}
		case "default_limit":
			limit, ok := registeredLimitInteger(value)
			if !ok || limit < -1 || limit > math.MaxInt32 {
				return ValidationError{Message: "The registered limit must be an integer between -1 and 2147483647."}
			}
			record.DefaultLimit = limit
		}
	}
	return nil
}

func registeredLimitInteger(value any) (int64, bool) {
	switch value := value.(type) {
	case int:
		return int64(value), true
	case int64:
		return value, true
	case float64:
		return int64(value), !math.IsNaN(value) && value >= -1 && value <= math.MaxInt32 && math.Trunc(value) == value
	case json.Number:
		if number, err := strconv.ParseInt(string(value), 10, 64); err == nil {
			return number, true
		}
		number, err := strconv.ParseFloat(string(value), 64)
		if err == nil {
			return registeredLimitInteger(number)
		}
	}
	return 0, false
}

func RegisteredLimitTarget(record domain.RegisteredLimit) map[string]any {
	var region, description any
	if record.RegionID != nil {
		region = *record.RegionID
	}
	if record.Description != nil {
		description = *record.Description
	}
	return map[string]any{
		"id": record.ID, "service_id": record.ServiceID, "region_id": region,
		"resource_name": record.ResourceName, "default_limit": record.DefaultLimit, "description": description,
	}
}
