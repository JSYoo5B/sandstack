package network

import (
	"errors"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrAddressScopeNotFound = errors.New("address scope not found")
	ErrAddressScopeInUse    = errors.New("address scope has subnet pools")
	ErrAddressScopeUnshare  = errors.New("shared address scope can't be unshared")
)

type AddressScopeLookupError struct {
	AddressScopeID string
}

func (e *AddressScopeLookupError) Error() string { return ErrAddressScopeNotFound.Error() }
func (e *AddressScopeLookupError) Unwrap() error { return ErrAddressScopeNotFound }

type Caller struct {
	ProjectID string
	Admin     bool
}

type AddressScopeCreate struct {
	Name      string
	Shared    bool
	IPVersion int
}

type AddressScopeUpdate struct {
	Name   *string
	Shared *bool
}

type AddressScopeListFilter struct {
	IDs         []string
	Names       []string
	ProjectIDs  []string
	TenantIDs   []string
	Shared      []bool
	IPVersions  []int
	AllProjects bool
}

func (f AddressScopeListFilter) matches(scope domain.AddressScope) bool {
	return (len(f.IDs) == 0 || slices.Contains(f.IDs, scope.ID)) &&
		(len(f.Names) == 0 || slices.Contains(f.Names, scope.Name)) &&
		(len(f.ProjectIDs) == 0 || slices.Contains(f.ProjectIDs, scope.ProjectID)) &&
		(len(f.TenantIDs) == 0 || slices.Contains(f.TenantIDs, scope.ProjectID)) &&
		(len(f.Shared) == 0 || slices.Contains(f.Shared, scope.Shared)) &&
		(len(f.IPVersions) == 0 || slices.Contains(f.IPVersions, scope.IPVersion))
}

func visibleAddressScope(scope domain.AddressScope, projectID string) bool {
	return scope.ProjectID == projectID || scope.Shared
}

func (s *Service) callerAddressScope(caller Caller, id string) (domain.AddressScope, error) {
	scope, ok := s.addressScopes[id]
	if !ok || !(caller.Admin || visibleAddressScope(scope, caller.ProjectID)) {
		return domain.AddressScope{}, &AddressScopeLookupError{AddressScopeID: id}
	}
	return scope, nil
}

func (s *Service) CreateAddressScope(projectID string, request AddressScopeCreate) (domain.AddressScope, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	id, err := s.allocateID(nil)
	if err != nil {
		return domain.AddressScope{}, err
	}
	scope := domain.AddressScope{
		ID: id, ProjectID: projectID, Name: request.Name, Shared: request.Shared, IPVersion: request.IPVersion,
	}
	s.addressScopes[id] = scope
	return scope, nil
}

func (s *Service) GetAddressScope(projectID, id string) (domain.AddressScope, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	scope, ok := s.addressScopes[id]
	if !ok || !visibleAddressScope(scope, projectID) {
		return domain.AddressScope{}, ErrAddressScopeNotFound
	}
	return scope, nil
}

func (s *Service) ListAddressScopesPage(
	projectID string, filter AddressScopeListFilter, options PageOptions,
) Page[domain.AddressScope] {
	s.mu.RLock()
	var marker *domain.AddressScope
	if scope, ok := s.addressScopes[options.Marker]; ok && options.Limit > 0 &&
		(filter.AllProjects || visibleAddressScope(scope, projectID)) {
		marker = &scope
	}
	scopes := []domain.AddressScope{}
	for _, scope := range s.addressScopes {
		if (filter.AllProjects || visibleAddressScope(scope, projectID)) && filter.matches(scope) {
			scopes = append(scopes, scope)
		}
	}
	s.mu.RUnlock()

	return paginate(scopes, options, marker, compareAddressScopes,
		func(scope domain.AddressScope) string { return scope.ID })
}

func compareAddressScopes(a, b domain.AddressScope) int {
	return strings.Compare(a.ID, b.ID)
}

func (s *Service) UpdateAddressScope(
	projectID, id string, changes AddressScopeUpdate,
) (domain.AddressScope, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	scope, ok := s.addressScopes[id]
	if !ok || !visibleAddressScope(scope, projectID) {
		return domain.AddressScope{}, ErrAddressScopeNotFound
	}
	if scope.Shared && changes.Shared != nil && !*changes.Shared {
		return domain.AddressScope{}, ErrAddressScopeUnshare
	}
	if changes.Name != nil {
		scope.Name = *changes.Name
	}
	if changes.Shared != nil {
		scope.Shared = *changes.Shared
	}
	s.addressScopes[id] = scope
	return scope, nil
}

func (s *Service) DeleteAddressScope(projectID string, caller Caller, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	scope, ok := s.addressScopes[id]
	if !ok || !visibleAddressScope(scope, projectID) {
		return ErrAddressScopeNotFound
	}
	for _, pool := range s.subnetPools {
		if pool.AddressScopeID == id && (caller.Admin || visibleSubnetPool(pool, caller.ProjectID)) {
			return ErrAddressScopeInUse
		}
	}
	delete(s.addressScopes, id)
	return nil
}
