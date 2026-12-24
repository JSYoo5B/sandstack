package network

import (
	"errors"
	"slices"
	"strconv"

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
	IPVersions  []string
	AllProjects bool
}

func (f AddressScopeListFilter) matches(scope domain.AddressScope) bool {
	return (len(f.IDs) == 0 || slices.Contains(f.IDs, scope.ID)) &&
		(len(f.Names) == 0 || slices.Contains(f.Names, scope.Name)) &&
		(len(f.ProjectIDs) == 0 || slices.Contains(f.ProjectIDs, scope.ProjectID)) &&
		(len(f.TenantIDs) == 0 || slices.Contains(f.TenantIDs, scope.ProjectID)) &&
		(len(f.Shared) == 0 || f.Shared[0] == scope.Shared) &&
		(len(f.IPVersions) == 0 || slices.Contains(f.IPVersions, strconv.Itoa(scope.IPVersion)))
}

func (s *Service) callerAddressScope(caller Caller, id string) (domain.AddressScope, error) {
	scope, ok := s.addressScopes[id]
	if !ok || !(caller.Admin || s.visibleAddressScope(scope, caller.ProjectID)) {
		return domain.AddressScope{}, &AddressScopeLookupError{AddressScopeID: id}
	}
	return scope, nil
}

func (s *Service) CreateAddressScope(projectID string, request AddressScopeCreate) (domain.AddressScope, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.createAddressScopeLocked(projectID, request)
}

func (s *Service) createAddressScopeLocked(projectID string, request AddressScopeCreate) (domain.AddressScope, error) {
	id, err := s.allocateID(nil)
	if err != nil {
		return domain.AddressScope{}, err
	}
	if request.Shared {
		if err := s.shareWithAllLocked(projectID, domain.RBACObjectAddressScope, id); err != nil {
			return domain.AddressScope{}, err
		}
	}
	scope := domain.AddressScope{ID: id, ProjectID: projectID, Name: request.Name, IPVersion: request.IPVersion}
	s.addressScopes[id] = scope
	return s.addressScopeView(scope, projectID), nil
}

func (s *Service) GetAddressScope(projectID, id string) (domain.AddressScope, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	scope, ok := s.addressScopes[id]
	if !ok || !s.visibleAddressScope(scope, projectID) {
		return domain.AddressScope{}, ErrAddressScopeNotFound
	}
	return s.addressScopeView(scope, projectID), nil
}

func (s *Service) ListAddressScopesPage(
	projectID string, filter AddressScopeListFilter, options PageOptions,
) Page[domain.AddressScope] {
	s.mu.RLock()
	var marker *domain.AddressScope
	if scope, ok := s.addressScopes[options.Marker]; ok && options.Limit > 0 &&
		(filter.AllProjects || s.visibleAddressScope(scope, projectID)) {
		view := s.addressScopeView(scope, projectID)
		marker = &view
	}
	scopes := []domain.AddressScope{}
	for _, scope := range s.addressScopes {
		scope = s.addressScopeView(scope, projectID)
		if (filter.AllProjects || s.visibleAddressScope(scope, projectID)) && filter.matches(scope) {
			scopes = append(scopes, scope)
		}
	}
	s.mu.RUnlock()

	return paginate(scopes, options, marker, addressScopeSortFields,
		func(scope domain.AddressScope) string { return scope.ID })
}

func (s *Service) UpdateAddressScope(
	projectID string, caller Caller, id string, changes AddressScopeUpdate, ifMatch ...*RevisionMatch,
) (domain.AddressScope, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	scope, ok := s.addressScopes[id]
	if !ok || !s.visibleAddressScope(scope, projectID) {
		return domain.AddressScope{}, ErrAddressScopeNotFound
	}
	shared := s.objectSharedWith(domain.RBACObjectAddressScope, id, caller.ProjectID)
	if shared && changes.Shared != nil && !*changes.Shared {
		return domain.AddressScope{}, ErrAddressScopeUnshare
	}
	if changes != (AddressScopeUpdate{}) {
		if err := refuseRevision(ifMatch); err != nil {
			return domain.AddressScope{}, err
		}
	}
	if changes.Shared != nil && *changes.Shared && !s.rbacPolicyExists(
		"", domain.RBACObjectAddressScope, id, domain.RBACActionAccessShared, domain.RBACTargetAllProjects,
	) {
		if err := s.shareWithAllLocked(caller.ProjectID, domain.RBACObjectAddressScope, id); err != nil {
			return domain.AddressScope{}, err
		}
	}
	if changes.Name != nil {
		scope.Name = *changes.Name
	}
	s.addressScopes[id] = scope
	return s.addressScopeView(scope, projectID), nil
}

func (s *Service) DeleteAddressScope(projectID string, caller Caller, id string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	scope, ok := s.addressScopes[id]
	if !ok || !s.visibleAddressScope(scope, projectID) {
		return ErrAddressScopeNotFound
	}
	for _, pool := range s.subnetPools {
		if pool.AddressScopeID == id && (caller.Admin || s.visibleSubnetPool(pool, caller.ProjectID)) {
			return ErrAddressScopeInUse
		}
	}
	if err := refuseRevision(ifMatch); err != nil {
		return err
	}
	delete(s.addressScopes, id)
	s.deleteRBACPoliciesForObject(domain.RBACObjectAddressScope, id)
	return nil
}
