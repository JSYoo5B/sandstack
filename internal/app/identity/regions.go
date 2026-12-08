package identity

import (
	"fmt"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var (
	RegionListFilters = []string{"parent_region_id"}

	regionColumns = catalogColumns{
		names:   []string{"id", "description", "parent_region_id"},
		lengths: map[string]int{"id": 255, "description": 255, "parent_region_id": 255},
	}
)

func (s *Service) ListRegions(token string, filters ListFilters) ([]domain.Region, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:list_regions", Filters: filters.Policy}); err != nil {
		return nil, err
	}
	return filterRecords(s.resources.ListRegions(), filters, regionColumns, RegionTarget), nil
}

func (s *Service) GetRegion(token, regionID string) (domain.Region, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:get_region"}); err != nil {
		return domain.Region{}, err
	}
	return s.region(regionID)
}

func (s *Service) CreateRegion(token string, body map[string]any) (domain.Region, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:create_region"}); err != nil {
		return domain.Region{}, err
	}
	if body == nil {
		return domain.Region{}, ErrUnexpected
	}
	body = normalizedKeys(body)
	if id, _ := body["id"].(string); id == "" {
		generated, err := s.newResourceID()
		if err != nil {
			return domain.Region{}, err
		}
		body["id"] = generated
	}
	return s.createRegion(body)
}

func (s *Service) PutRegion(token, regionID string, body map[string]any) (domain.Region, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:create_region"}); err != nil {
		return domain.Region{}, err
	}
	if body == nil {
		return domain.Region{}, ErrUnexpected
	}
	body = normalizedKeys(body)
	id, given := body["id"]
	if !given {
		body["id"] = regionID
	} else if id != regionID {
		return domain.Region{}, ValidationError{Message: fmt.Sprintf(
			`Conflicting region IDs specified: "%s" != "%s"`, regionID, pythonText(id))}
	}
	return s.createRegion(body)
}

func (s *Service) UpdateRegion(token, regionID string, body map[string]any) (domain.Region, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:update_region"}); err != nil {
		return domain.Region{}, err
	}
	if err := requireMatchingID(body, regionID); err != nil {
		return domain.Region{}, err
	}
	if parentID, _ := body["parent_region_id"].(string); parentID != "" {
		if _, err := s.region(parentID); err != nil {
			return domain.Region{}, err
		}
	}
	region, err := s.region(regionID)
	if err != nil {
		return domain.Region{}, err
	}
	for key, value := range body {
		applyRegionAttribute(&region, key, value)
	}
	for parentID, seen := region.ParentRegionID, map[string]bool{}; parentID != "" && !seen[parentID]; {
		if parentID == region.ID {
			return domain.Region{}, ValidationError{Message: "The specified parent region " + parentID +
				" would create a circular region hierarchy."}
		}
		seen[parentID] = true
		parent, _ := s.resources.GetRegion(parentID)
		parentID = parent.ParentRegionID
	}
	s.resources.UpdateRegion(region)
	return s.region(regionID)
}

func (s *Service) DeleteRegion(token, regionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:delete_region"}); err != nil {
		return err
	}
	if _, err := s.region(regionID); err != nil {
		return err
	}
	if s.regionHasEndpoints(regionID) {
		return RefusedError{Message: "Unable to delete region " + regionID +
			" because it or its child regions have associated endpoints."}
	}
	for _, limit := range s.resources.ListRegisteredLimits() {
		if limit.RegionID == nil {
			continue
		}
		for id := *limit.RegionID; id != ""; {
			if id == regionID {
				return ErrUnexpected
			}
			region, found := s.resources.GetRegion(id)
			if !found {
				break
			}
			id = region.ParentRegionID
		}
	}
	s.resources.DeleteRegion(regionID)
	return nil
}

func (s *Service) createRegion(body map[string]any) (domain.Region, error) {
	id, _ := body["id"].(string)
	if _, exists := s.resources.GetRegion(id); exists {
		return domain.Region{}, ConflictError{Kind: "region", Details: "Duplicate ID, " + id + "."}
	}
	region := domain.Region{ID: id, Extra: domain.Attributes{}}
	for key, value := range body {
		applyRegionAttribute(&region, key, value)
	}
	if region.ParentRegionID != "" {
		if _, found := s.resources.GetRegion(region.ParentRegionID); !found {
			return domain.Region{}, NotFoundError{Kind: "region", ID: region.ParentRegionID}
		}
	}
	if !s.resources.CreateRegion(region) {
		return domain.Region{}, ConflictError{Kind: "region", Details: "Duplicate ID, " + id + "."}
	}
	return s.region(id)
}

func (s *Service) region(regionID string) (domain.Region, error) {
	region, found := s.resources.GetRegion(regionID)
	if !found {
		return domain.Region{}, NotFoundError{Kind: "region", ID: regionID}
	}
	return region, nil
}

func (s *Service) regionHasEndpoints(regionID string) bool {
	regions := s.resources.ListRegions()
	endpoints := s.resources.ListEndpoints()
	seen := map[string]bool{}
	var walk func(string) bool
	walk = func(id string) bool {
		if seen[id] {
			return false
		}
		seen[id] = true
		for _, endpoint := range endpoints {
			if endpoint.RegionID == id {
				return true
			}
		}
		for _, region := range regions {
			if region.ParentRegionID == id && walk(region.ID) {
				return true
			}
		}
		return false
	}
	return walk(regionID)
}

func applyRegionAttribute(region *domain.Region, key string, value any) {
	switch key {
	case "id":
	case "description":
		region.Description, _ = value.(string)
	case "parent_region_id":
		region.ParentRegionID, _ = value.(string)
	default:
		region.Extra[key] = value
	}
}

func RegionTarget(region domain.Region) map[string]any {
	target := attributes(region.Extra)
	target["id"] = region.ID
	target["description"] = region.Description
	target["parent_region_id"] = nilIfEmpty(region.ParentRegionID)
	return target
}

func (s *Service) enforceToken(token string, request PolicyRequest) error {
	current, err := s.session(token)
	if err != nil {
		return err
	}
	return s.enforce(current, request)
}

func pythonText(value any) string {
	switch typed := value.(type) {
	case nil:
		return "None"
	case string:
		return typed
	case bool:
		if typed {
			return "True"
		}
		return "False"
	}
	return fmt.Sprint(value)
}
