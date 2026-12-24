package identity

import (
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var PolicyListFilters = []string{"type"}

func (s *Service) ListPolicies(
	token string, filters ListFilters, limit string,
) ([]domain.Policy, ListPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:list_policies", Filters: filters.Policy}); err != nil {
		return nil, ListPage{}, err
	}
	return controllerLimitPage(filterRecords(s.resources.ListPolicies(), filters, catalogColumns{}, PolicyTarget), limit)
}

func (s *Service) GetPolicy(token, policyID string) (domain.Policy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:get_policy"}); err != nil {
		return domain.Policy{}, err
	}
	return s.policy(policyID)
}

func (s *Service) CreatePolicy(token string, body map[string]any, check func() error) (domain.Policy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:create_policy"}); err != nil {
		return domain.Policy{}, err
	}
	if err := check(); err != nil {
		return domain.Policy{}, err
	}
	id, err := s.newResourceID()
	if err != nil {
		return domain.Policy{}, err
	}
	policy := domain.Policy{ID: id, Extra: domain.Attributes{}}
	for key, value := range normalizedKeys(body) {
		applyPolicyAttribute(&policy, key, value)
	}
	if !s.resources.CreatePolicy(policy) {
		return domain.Policy{}, ConflictError{Kind: "policy", Details: "Duplicate ID, " + id + "."}
	}
	return s.policy(id)
}

func (s *Service) UpdatePolicy(token, policyID string, body map[string]any, check func() error) (domain.Policy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:update_policy"}); err != nil {
		return domain.Policy{}, err
	}
	if err := check(); err != nil {
		return domain.Policy{}, err
	}
	if id, present := body["id"]; present && id != policyID {
		return domain.Policy{}, ValidationError{Message: "Cannot change policy ID"}
	}
	policy, err := s.policy(policyID)
	if err != nil {
		return domain.Policy{}, err
	}
	for key, value := range body {
		applyPolicyAttribute(&policy, key, value)
	}
	s.resources.UpdatePolicy(policy)
	return s.policy(policyID)
}

func (s *Service) DeletePolicy(token, policyID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:delete_policy"}); err != nil {
		return err
	}
	if !s.resources.DeletePolicy(policyID) {
		return NotFoundError{Kind: "policy", ID: policyID}
	}
	return nil
}

func (s *Service) CheckPolicyAssociation(token string, association domain.PolicyAssociation) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.requirePolicyAssociation(token, "check", association); err != nil {
		return err
	}
	for _, existing := range s.resources.ListPolicyAssociations() {
		if existing == association {
			return nil
		}
	}
	return MissingError{Message: "Could not find policy association."}
}

func (s *Service) SetPolicyAssociation(token string, association domain.PolicyAssociation) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.requirePolicyAssociation(token, "create", association); err != nil {
		return err
	}
	s.resources.SetPolicyAssociation(association)
	return nil
}

func (s *Service) RemovePolicyAssociation(token string, association domain.PolicyAssociation) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.requirePolicyAssociation(token, "delete", association); err != nil {
		return err
	}
	s.resources.RemovePolicyAssociation(association)
	return nil
}

func (s *Service) ListPolicyEndpoints(token, policyID string) ([]domain.Endpoint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:list_endpoints_for_policy"}); err != nil {
		return nil, err
	}
	if _, err := s.policy(policyID); err != nil {
		return nil, err
	}
	endpoints := s.resources.ListEndpoints()
	matched := []domain.Endpoint{}
	for _, association := range s.resources.ListPolicyAssociations() {
		if association.PolicyID != policyID {
			continue
		}
		switch {
		case association.EndpointID != "":
			endpoint, err := s.endpoint(association.EndpointID)
			if err != nil {
				return nil, err
			}
			matched = append(matched, endpoint)
		case association.RegionID == "":
			for _, endpoint := range endpoints {
				if endpoint.ServiceID == association.ServiceID {
					matched = append(matched, endpoint)
				}
			}
		default:
			matched = append(matched, s.regionTreeEndpoints(association.ServiceID, association.RegionID, endpoints)...)
		}
	}
	return matched, nil
}

func (s *Service) PolicyForEndpoint(token, endpointID string) (domain.Policy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.enforceToken(token, PolicyRequest{Action: "identity:get_policy_for_endpoint"}); err != nil {
		return domain.Policy{}, err
	}
	endpoint, err := s.endpoint(endpointID)
	if err != nil {
		return domain.Policy{}, err
	}
	if policyID, found := s.associatedPolicy(domain.PolicyAssociation{EndpointID: endpointID}); found {
		return s.policy(policyID)
	}
	examined := map[string]bool{}
	regionID := ""
	if endpoint.RegionID != nil {
		regionID = *endpoint.RegionID
	}
	for regionID != "" && !examined[regionID] {
		target := domain.PolicyAssociation{ServiceID: endpoint.ServiceID, RegionID: regionID}
		if policyID, found := s.associatedPolicy(target); found {
			return s.policy(policyID)
		}
		examined[regionID] = true
		region, err := s.region(regionID)
		if err != nil {
			return domain.Policy{}, err
		}
		regionID = region.ParentRegionID
	}
	if policyID, found := s.associatedPolicy(domain.PolicyAssociation{ServiceID: endpoint.ServiceID}); found {
		return s.policy(policyID)
	}
	return domain.Policy{}, MissingError{Message: "No policy is associated with endpoint " + endpointID + "."}
}

func (s *Service) requirePolicyAssociation(token, operation string, association domain.PolicyAssociation) error {
	target := "service"
	switch {
	case association.EndpointID != "":
		target = "endpoint"
	case association.RegionID != "":
		target = "region_and_service"
	}
	if err := s.enforceToken(token, PolicyRequest{
		Action: "identity:" + operation + "_policy_association_for_" + target,
	}); err != nil {
		return err
	}
	if _, err := s.policy(association.PolicyID); err != nil {
		return err
	}
	if association.EndpointID != "" {
		_, err := s.endpoint(association.EndpointID)
		return err
	}
	if _, err := s.service(association.ServiceID); err != nil {
		return err
	}
	if association.RegionID != "" {
		_, err := s.region(association.RegionID)
		return err
	}
	return nil
}

func (s *Service) associatedPolicy(target domain.PolicyAssociation) (string, bool) {
	for _, association := range s.resources.ListPolicyAssociations() {
		if association.SameTarget(target) {
			return association.PolicyID, true
		}
	}
	return "", false
}

func (s *Service) regionTreeEndpoints(serviceID, regionID string, endpoints []domain.Endpoint) []domain.Endpoint {
	regions := s.resources.ListRegions()
	found := []domain.Endpoint{}
	examined := map[string]bool{}
	var walk func(string)
	walk = func(id string) {
		if examined[id] {
			return
		}
		examined[id] = true
		for _, endpoint := range endpoints {
			if endpoint.ServiceID == serviceID && endpoint.InRegion(id) {
				found = append(found, endpoint)
			}
		}
		for _, region := range regions {
			if region.ParentRegionID == id {
				walk(region.ID)
			}
		}
	}
	walk(regionID)
	return found
}

func (s *Service) policy(policyID string) (domain.Policy, error) {
	policy, found := s.resources.GetPolicy(policyID)
	if !found {
		return domain.Policy{}, NotFoundError{Kind: "policy", ID: policyID}
	}
	return policy, nil
}

func applyPolicyAttribute(policy *domain.Policy, key string, value any) {
	switch key {
	case "id":
	case "type":
		policy.Type, _ = value.(string)
	case "blob":
		policy.Blob = value
	default:
		policy.Extra[key] = value
	}
}

func PolicyTarget(policy domain.Policy) map[string]any {
	target := attributes(policy.Extra)
	target["id"] = policy.ID
	target["type"] = policy.Type
	target["blob"] = policy.Blob
	return target
}
