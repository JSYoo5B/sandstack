package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (s *Service) ListTokenDomains(token string) ([]domain.DomainRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return nil, err
	}
	if err := s.enforce(current, PolicyRequest{Action: "identity:get_auth_domains"}); err != nil {
		return nil, err
	}
	domains := []domain.DomainRecord{}
	for _, domainID := range s.resources.AssignmentGraph().DomainIDsForUser(current.user.ID) {
		if found, ok := s.resources.GetDomain(domainID); ok {
			domains = append(domains, found)
		}
	}
	return domains, nil
}

func (s *Service) HasSystemAccess(token string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return false, err
	}
	if err := s.enforce(current, PolicyRequest{Action: "identity:get_auth_system"}); err != nil {
		return false, err
	}
	return len(s.resources.AssignmentGraph().Direct(domain.AssignmentFilter{
		UserID: current.user.ID, System: true,
	})) > 0, nil
}

func (s *Service) GetDomain(token, domainID string) (domain.DomainRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return domain.DomainRecord{}, err
	}
	target := map[string]any{}
	found, exists := s.resources.GetDomain(domainID)
	if exists {
		target["domain"] = DomainTarget(found)
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:get_domain",
		PathParams: map[string]string{"domain_id": domainID},
		Target:     target,
	}); err != nil {
		return domain.DomainRecord{}, err
	}
	if !exists {
		return domain.DomainRecord{}, NotFoundError{Kind: "domain", ID: domainID}
	}
	return found, nil
}

func (s *Service) Catalog() []domain.CatalogEntry {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.catalog)
}

func (s *Service) LookupGroup(groupID string) (domain.GroupRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.resources.GetGroup(groupID)
}
