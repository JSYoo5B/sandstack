package identity_test

import (
	"encoding/json"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/stretchr/testify/assert"
)

func (s *CatalogSuite) TestRegisteredLimitBulkIsAtomicAndChecksReferencesBeforeDuplicates() {
	body := map[string]any{
		"service_id": catalogComputeServiceID, "resource_name": " instances ", "default_limit": int64(-1),
	}
	_, err := s.service.CreateRegisteredLimits(s.member, []map[string]any{body})
	s.ErrorIs(err, app.ErrForbidden)
	_, err = s.service.CreateRegisteredLimits(s.admin, []map[string]any{body, body})
	s.ErrorIs(err, app.ErrConflict)
	listed, err := s.service.ListRegisteredLimits(s.member, app.ListFilters{})
	s.Require().NoError(err)
	s.Empty(listed)
	created, err := s.service.CreateRegisteredLimits(s.admin, []map[string]any{body, {
		"service_id": catalogComputeServiceID, "resource_name": "cores", "default_limit": json.Number("2147483647.0"),
		"region_id": app.BootstrapRegionID, "description": "literal %+ value",
	}})
	s.Require().NoError(err)
	s.Require().Len(created, 2)
	s.Nil(created[0].RegionID)
	s.Nil(created[0].Description)
	s.Equal(" instances ", created[0].ResourceName)
	s.Equal(int64(-1), created[0].DefaultLimit)
	s.Equal(int64(2147483647), created[1].DefaultLimit)
	_, err = s.service.CreateRegisteredLimits(s.admin, []map[string]any{body, {
		"service_id": "missing-service", "resource_name": "other", "default_limit": 1,
	}})
	s.EqualError(err, "Expecting to find service_id in registered_limit. The server could not comply with the request "+
		"since it is either malformed or otherwise incorrect. The client is assumed to be in error.")
	listed, err = s.service.ListRegisteredLimits(s.member, app.NewListFilters(map[string][]string{
		"resource_name__contains": {"core"}, "region_id": {app.BootstrapRegionID},
	}, app.RegisteredLimitListFilters...))
	s.Require().NoError(err)
	s.Equal(created[1:], listed)
	listed, err = s.service.ListRegisteredLimits(s.member, app.NewListFilters(map[string][]string{
		"resource_name": {"cores", "instances"},
	}, app.RegisteredLimitListFilters...))
	s.Require().NoError(err)
	s.Empty(listed)
	all, err := s.service.ListRegisteredLimits(s.member, app.ListFilters{})
	s.Require().NoError(err)
	s.Equal(created, all)
}

func (s *CatalogSuite) TestRegisteredLimitPoliciesUseRealSystemDomainAndUnscopedTokens() {
	system, err := s.service.IssueAdminToken(true)
	s.Require().NoError(err)
	created, err := s.service.CreateRegisteredLimits(system.ID, []map[string]any{{
		"service_id": catalogComputeServiceID, "resource_name": "cores", "default_limit": 1,
	}})
	s.Require().NoError(err)
	s.Require().Len(created, 1)
	updated, err := s.service.UpdateRegisteredLimit(system.ID, created[0].ID, map[string]any{"default_limit": 2})
	s.Require().NoError(err)
	s.Equal(int64(2), updated.DefaultLimit)
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		DomainID: s.fixture.User.Domain.ID, UserID: s.fixture.User.ID, RoleID: app.AdminRoleID,
	}))
	_, credentials := testIdentity()
	credentials.Scope = domain.Scope{Domain: domain.Selector{ID: s.fixture.User.Domain.ID}}
	domainAdmin, err := s.service.Authenticate(credentials)
	s.Require().NoError(err)
	read, err := s.service.GetRegisteredLimit(domainAdmin.ID, updated.ID)
	s.Require().NoError(err)
	s.Equal(updated, read)
	listed, err := s.service.ListRegisteredLimits(domainAdmin.ID, app.ListFilters{})
	s.Require().NoError(err)
	s.Equal([]domain.RegisteredLimit{updated}, listed)
	_, err = s.service.CreateRegisteredLimits(domainAdmin.ID, []map[string]any{{
		"service_id": catalogComputeServiceID, "resource_name": "instances", "default_limit": 1,
	}})
	s.ErrorIs(err, app.ErrForbidden)
	_, err = s.service.UpdateRegisteredLimit(domainAdmin.ID, updated.ID, map[string]any{"default_limit": 3})
	s.ErrorIs(err, app.ErrForbidden)
	s.ErrorIs(s.service.DeleteRegisteredLimit(domainAdmin.ID, updated.ID), app.ErrForbidden)
	credentials.Scope = domain.Scope{}
	unscoped, err := s.service.Authenticate(credentials)
	s.Require().NoError(err)
	s.Require().True(unscoped.Unscoped())
	read, err = s.service.GetRegisteredLimit(unscoped.ID, updated.ID)
	s.Require().NoError(err)
	s.Equal(updated, read)
	listed, err = s.service.ListRegisteredLimits(unscoped.ID, app.ListFilters{})
	s.Require().NoError(err)
	s.Equal([]domain.RegisteredLimit{updated}, listed)
	_, err = s.service.CreateRegisteredLimits(unscoped.ID, []map[string]any{{
		"service_id": catalogComputeServiceID, "resource_name": "instances", "default_limit": 1,
	}})
	s.ErrorIs(err, app.ErrForbidden)
	_, err = s.service.UpdateRegisteredLimit(unscoped.ID, updated.ID, map[string]any{"default_limit": 3})
	s.ErrorIs(err, app.ErrForbidden)
	s.ErrorIs(s.service.DeleteRegisteredLimit(unscoped.ID, updated.ID), app.ErrForbidden)
	s.Require().NoError(s.service.DeleteRegisteredLimit(system.ID, updated.ID))
	_, err = s.service.GetRegisteredLimit(system.ID, updated.ID)
	s.ErrorIs(err, app.ErrNotFound)
}

func (s *CatalogSuite) TestRegisteredLimitUpdatesKeepNullsAndNativeTupleConflict() {
	created, err := s.service.CreateRegisteredLimits(s.admin, []map[string]any{{
		"service_id": catalogComputeServiceID, "resource_name": "cores", "default_limit": 10.0,
		"region_id": app.BootstrapRegionID, "description": "original",
	}})
	s.Require().NoError(err)
	s.Require().Len(created, 1)
	baseline := created[0].Clone()
	*created[0].RegionID = "caller mutation"
	*created[0].Description = "caller mutation"
	current, err := s.service.GetRegisteredLimit(s.member, baseline.ID)
	s.Require().NoError(err)
	s.Equal(baseline, current)
	for _, field := range []string{"service_id", "region_id", "resource_name"} {
		value := map[string]any{
			"service_id": baseline.ServiceID, "region_id": *baseline.RegionID, "resource_name": baseline.ResourceName,
		}[field]
		_, err = s.service.UpdateRegisteredLimit(s.admin, baseline.ID, map[string]any{field: value})
		s.ErrorIs(err, app.ErrConflict)
	}
	_, err = s.service.UpdateRegisteredLimit(s.admin, "missing", map[string]any{"region_id": "missing-region"})
	s.ErrorIs(err, app.ErrValidation)
	_, err = s.service.UpdateRegisteredLimit(s.member, "missing", map[string]any{"region_id": "missing-region"})
	s.ErrorIs(err, app.ErrForbidden)
	updated, err := s.service.UpdateRegisteredLimit(s.admin, baseline.ID, map[string]any{
		"default_limit": json.Number("1e1"), "description": nil,
	})
	s.Require().NoError(err)
	s.Nil(updated.Description)
	s.Equal(baseline.RegionID, updated.RegionID)
	cleared, err := s.service.UpdateRegisteredLimit(s.admin, baseline.ID, map[string]any{"region_id": nil})
	s.Require().NoError(err)
	s.Nil(cleared.RegionID)
	_, err = s.service.UpdateRegisteredLimit(s.admin, baseline.ID, map[string]any{"region_id": nil})
	s.ErrorIs(err, app.ErrConflict)
	_, err = s.service.UpdateRegisteredLimit(s.admin, baseline.ID, map[string]any{"default_limit": 1.5})
	s.ErrorIs(err, app.ErrValidation)
	current, err = s.service.GetRegisteredLimit(s.member, baseline.ID)
	s.Require().NoError(err)
	s.Equal(cleared, current)
	s.Require().NoError(s.service.DeleteRegisteredLimit(s.admin, baseline.ID))
	_, err = s.service.GetRegisteredLimit(s.member, baseline.ID)
	s.EqualError(err, "Could not find registered limit for "+baseline.ID+".")
}

func (s *CatalogSuite) TestRegisteredLimitForeignKeysPreserveServiceAndRegionSubtreeUntilRemoved() {
	service := s.createService(map[string]any{"type": "custom"})
	parent, err := s.service.CreateRegion(s.admin, map[string]any{"id": "parent"})
	s.Require().NoError(err)
	child, err := s.service.CreateRegion(s.admin, map[string]any{"id": "child", "parent_region_id": parent.ID})
	s.Require().NoError(err)
	created, err := s.service.CreateRegisteredLimits(s.admin, []map[string]any{{
		"service_id": service.ID, "region_id": child.ID, "resource_name": "resource", "default_limit": 1,
	}})
	s.Require().NoError(err)
	s.ErrorIs(s.service.DeleteService(s.admin, service.ID), app.ErrUnexpected)
	s.ErrorIs(s.service.DeleteRegion(s.admin, parent.ID), app.ErrUnexpected)
	_, err = s.service.GetRegion(s.admin, child.ID)
	s.Require().NoError(err)
	_, err = s.service.GetService(s.admin, service.ID)
	s.Require().NoError(err)
	s.Require().NoError(s.service.DeleteRegisteredLimit(s.admin, created[0].ID))
	s.Require().NoError(s.service.DeleteRegion(s.admin, parent.ID))
	s.Require().NoError(s.service.DeleteService(s.admin, service.ID))
	_, err = s.service.CreateRegisteredLimits(s.admin, []map[string]any{{
		"service_id": catalogComputeServiceID, "resource_name": "reset", "default_limit": 1,
	}})
	s.Require().NoError(err)
	s.service.Reset()
	admin, err := s.service.IssueAdminToken(false)
	s.Require().NoError(err)
	remaining, err := s.service.ListRegisteredLimits(admin.ID, app.ListFilters{})
	s.Require().NoError(err)
	assert.Empty(s.T(), remaining)
}

func (s *CatalogSuite) TestRegisteredLimitPagesLimitFilteredRowsAndReportOnlyActualTruncation() {
	created, err := s.service.CreateRegisteredLimits(s.admin, []map[string]any{
		{"service_id": catalogComputeServiceID, "resource_name": "excluded", "default_limit": 1},
		{"service_id": catalogComputeServiceID, "resource_name": "selected-a", "default_limit": 2},
		{"service_id": catalogComputeServiceID, "resource_name": "selected-b", "default_limit": 3},
	})
	s.Require().NoError(err)
	filters := app.NewListFilters(map[string][]string{"resource_name__startswith": {"selected"}}, app.RegisteredLimitListFilters...)
	unbounded, err := s.service.ListRegisteredLimitsPage(s.member, filters, nil)
	s.Require().NoError(err)
	s.Equal(created[1:], unbounded.RegisteredLimits)
	s.False(unbounded.Truncated)
	for _, test := range []struct {
		limit     int
		length    int
		truncated bool
	}{
		{0, 0, true}, {1, 1, true}, {2, 2, false}, {3, 2, false},
	} {
		page, err := s.service.ListRegisteredLimitsPage(s.member, filters, &test.limit)
		s.Require().NoError(err)
		s.Equal(created[1:1+test.length], page.RegisteredLimits)
		s.Equal(test.truncated, page.Truncated)
	}
	zero := 0
	empty, err := s.service.ListRegisteredLimitsPage(s.member,
		app.NewListFilters(map[string][]string{"resource_name": {"missing"}}, app.RegisteredLimitListFilters...), &zero)
	s.Require().NoError(err)
	s.Empty(empty.RegisteredLimits)
	s.False(empty.Truncated)
	_, err = s.service.ListRegisteredLimitsPage("invalid-token", filters, &zero)
	s.ErrorIs(err, app.ErrInvalidToken)
	negative := -1
	_, err = s.service.ListRegisteredLimitsPage(s.member, filters, &negative)
	s.ErrorIs(err, app.ErrUnexpected)
	all, err := s.service.ListRegisteredLimits(s.member, app.ListFilters{})
	s.Require().NoError(err)
	s.Equal(created, all)
}
