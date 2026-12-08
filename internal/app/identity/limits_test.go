package identity_test

import (
	"encoding/json"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (s *CatalogSuite) TestLimitAtomicReferencesRegistrationGuardsAndTruthfulPatch() {
	registrations, err := s.service.CreateRegisteredLimits(s.admin, []map[string]any{{
		"service_id": catalogComputeServiceID, "resource_name": "cores", "default_limit": 8,
	}})
	s.Require().NoError(err)
	body := map[string]any{
		"service_id": catalogComputeServiceID, "resource_name": "cores",
		"project_id": s.fixture.Project.ID, "resource_limit": json.Number("4.0"),
		"description": "original",
	}
	_, err = s.service.CreateLimits(s.admin, []map[string]any{body, body})
	s.ErrorIs(err, app.ErrConflict)
	page, err := s.service.ListLimitsPage(s.admin, app.ListFilters{}, nil)
	s.Require().NoError(err)
	s.Empty(page.Limits)
	_, err = s.service.CreateLimits(s.admin, []map[string]any{body, {
		"service_id": "missing", "resource_name": "cores", "project_id": s.fixture.Project.ID, "resource_limit": 1,
	}})
	s.EqualError(err, "Expecting to find service_id in limit. The server could not comply with the request "+
		"since it is either malformed or otherwise incorrect. The client is assumed to be in error.")
	created, err := s.service.CreateLimits(s.admin, []map[string]any{body})
	s.Require().NoError(err)
	s.Require().Len(created, 1)
	s.Equal(registrations[0].ID, created[0].RegisteredLimitID)
	_, err = s.service.UpdateRegisteredLimit(s.admin, registrations[0].ID, map[string]any{"default_limit": 9})
	s.ErrorIs(err, app.ErrForbidden)
	s.ErrorIs(s.service.DeleteRegisteredLimit(s.admin, registrations[0].ID), app.ErrForbidden)

	patched, err := s.service.UpdateLimit(s.admin, created[0].ID, map[string]any{"resource_limit": 0, "description": ""})
	s.Require().NoError(err)
	s.Equal(created[0], patched)
	patched, err = s.service.UpdateLimit(s.admin, created[0].ID, map[string]any{
		"resource_limit": -1, "description": "new",
	})
	s.Require().NoError(err)
	s.Equal(int64(-1), patched.ResourceLimit)
	s.Equal("new", *patched.Description)
	s.Equal("original", *created[0].Description)
	*patched.Description = "caller mutation"
	current, err := s.service.GetLimit(s.member, created[0].ID)
	s.Require().NoError(err)
	s.Equal("new", *current.Description)
	_, err = s.service.UpdateLimit(s.admin, current.ID, map[string]any{"resource_limit": 1.5, "description": "partial"})
	s.ErrorIs(err, app.ErrValidation)
	current, err = s.service.GetLimit(s.admin, current.ID)
	s.Require().NoError(err)
	s.Equal("new", *current.Description)
	s.Require().NoError(s.service.DeleteLimit(s.admin, current.ID))
	s.Require().NoError(s.service.DeleteRegisteredLimit(s.admin, registrations[0].ID))
}

func (s *CatalogSuite) TestLimitRegistrationTupleAndNullableOwners() {
	_, err := s.service.CreateRegisteredLimits(s.admin, []map[string]any{{
		"service_id": catalogComputeServiceID, "resource_name": "cores", "default_limit": 1,
	}})
	s.Require().NoError(err)
	_, err = s.service.CreateLimits(s.admin, []map[string]any{{
		"service_id": catalogComputeServiceID, "resource_name": "cores", "region_id": app.BootstrapRegionID,
		"project_id": s.fixture.Project.ID, "resource_limit": 1,
	}})
	s.ErrorIs(err, app.ErrForbidden)
	_, err = s.service.CreateLimits(s.admin, []map[string]any{{
		"service_id": catalogComputeServiceID, "resource_name": "cores", "project_id": nil, "resource_limit": 0,
	}})
	s.ErrorIs(err, app.ErrUnexpected)
	_, err = s.service.CreateLimits(s.admin, []map[string]any{{
		"service_id": catalogComputeServiceID, "resource_name": "unregistered", "project_id": nil, "resource_limit": 0,
	}})
	s.ErrorIs(err, app.ErrForbidden)
	created, err := s.service.CreateLimits(s.admin, []map[string]any{{
		"service_id": catalogComputeServiceID, "resource_name": "cores", "domain_id": nil, "resource_limit": 0,
	}})
	s.Require().NoError(err)
	s.Nil(created[0].ProjectID)
	s.Nil(created[0].DomainID)
	s.Nil(created[0].Description)
	s.Nil(created[0].RegionID)
	s.Equal(int64(0), created[0].ResourceLimit)
	// The native project branch does not conflict with an existing NULL-owner row.
	owned, err := s.service.CreateLimits(s.admin, []map[string]any{{
		"service_id": catalogComputeServiceID, "resource_name": "cores",
		"project_id": s.fixture.Project.ID, "resource_limit": 2,
	}})
	s.Require().NoError(err)
	s.Len(owned, 1)
	zero := 0
	page, err := s.service.ListLimitsPage(s.admin, app.ListFilters{}, &zero)
	s.Require().NoError(err)
	s.Empty(page.Limits)
	s.True(page.Truncated)
	exact := 2
	page, err = s.service.ListLimitsPage(s.admin, app.ListFilters{}, &exact)
	s.Require().NoError(err)
	s.Len(page.Limits, 2)
	s.False(page.Truncated)
	filters := app.NewListFilters(map[string][]string{
		"project_id": {s.fixture.Project.ID, "other"},
	}, app.LimitListFilters...)
	page, err = s.service.ListLimitsPage(s.admin, filters, nil)
	s.Require().NoError(err)
	s.Empty(page.Limits)
}

func (s *grantSuite) TestLimitsFlatModelScopeAndDomainVisibilityAfterLimiting() {
	service, err := s.service.CreateService(s.admin, map[string]any{"type": "compute"})
	s.Require().NoError(err)
	_, err = s.service.CreateRegisteredLimits(s.admin, []map[string]any{{
		"service_id": service.ID, "resource_name": "cores", "default_limit": 10,
	}})
	s.Require().NoError(err)
	domainID := s.createDomain("limit-domain")
	projectID := s.createProject("limit-project", domainID)
	userID := s.createUser("limit-reader", domainID)
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		DomainID: domainID, UserID: userID, RoleID: app.ReaderRoleID,
	}))
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		ProjectID: projectID, UserID: userID, RoleID: app.MemberRoleID,
	}))
	domainToken, err := s.authenticate(userID, domain.Scope{Domain: domain.Selector{ID: domainID}})
	s.Require().NoError(err)
	projectToken, err := s.authenticate(userID, domain.Scope{Project: domain.Selector{ID: projectID}})
	s.Require().NoError(err)
	unscoped, err := s.authenticate(userID, domain.Scope{})
	s.Require().NoError(err)
	system, err := s.service.IssueAdminToken(true)
	s.Require().NoError(err)
	created, err := s.service.CreateLimits(system.ID, []map[string]any{
		{"service_id": service.ID, "resource_name": "cores", "project_id": "project-id", "resource_limit": 1},
		{"service_id": service.ID, "resource_name": "cores", "project_id": projectID, "resource_limit": 2},
		{"service_id": service.ID, "resource_name": "cores", "project_id": domainID, "resource_limit": 3},
	})
	s.Require().NoError(err)
	s.Nil(created[2].ProjectID)
	s.Equal(domainID, *created[2].DomainID)
	model, err := s.service.GetLimitModel(unscoped.ID)
	s.Require().NoError(err)
	s.Equal("flat", model.Name)
	s.Equal("Limit enforcement and validation does not take project hierarchy into consideration.", model.Description)
	page, err := s.service.ListLimitsPage(unscoped.ID, app.ListFilters{}, nil)
	s.Require().NoError(err)
	s.Empty(page.Limits)
	page, err = s.service.ListLimitsPage(projectToken.ID, app.ListFilters{}, nil)
	s.Require().NoError(err)
	s.Equal(created[1:2], page.Limits)
	page, err = s.service.ListLimitsPage(domainToken.ID, app.ListFilters{}, nil)
	s.Require().NoError(err)
	s.Equal(created[1:], page.Limits)
	one := 1
	page, err = s.service.ListLimitsPage(domainToken.ID, app.ListFilters{}, &one)
	s.Require().NoError(err)
	s.Empty(page.Limits)
	s.True(page.Truncated)
	_, err = s.service.GetLimit(domainToken.ID, created[1].ID)
	s.Require().NoError(err)
	_, err = s.service.GetLimit(projectToken.ID, created[0].ID)
	s.ErrorIs(err, app.ErrForbidden)
	_, err = s.service.GetLimit(projectToken.ID, "missing")
	s.ErrorIs(err, app.ErrForbidden)
	_, err = s.service.GetLimit(system.ID, "missing")
	s.ErrorIs(err, app.ErrNotFound)
	_, err = s.service.UpdateLimit(domainToken.ID, created[1].ID, map[string]any{"resource_limit": 5})
	s.ErrorIs(err, app.ErrForbidden)
	_, err = s.service.GetLimit(unscoped.ID, created[1].ID)
	s.ErrorIs(err, app.ErrForbidden)
	// A service role broadens collection visibility, but not single-limit policy.
	serviceUser := s.createUser("limit-service", domainID)
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		ProjectID: projectID, UserID: serviceUser, RoleID: app.ServiceRoleID,
	}))
	serviceToken, err := s.authenticate(serviceUser, domain.Scope{Project: domain.Selector{ID: projectID}})
	s.Require().NoError(err)
	page, err = s.service.ListLimitsPage(serviceToken.ID, app.ListFilters{}, nil)
	s.Require().NoError(err)
	s.Equal(created, page.Limits)
	_, err = s.service.GetLimit(serviceToken.ID, created[0].ID)
	s.ErrorIs(err, app.ErrForbidden)
	_, err = s.service.GetLimit(serviceToken.ID, created[1].ID)
	s.Require().NoError(err)
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		System: true, UserID: serviceUser, RoleID: app.ServiceRoleID,
	}))
	systemService, err := s.authenticate(serviceUser, domain.Scope{System: true})
	s.Require().NoError(err)
	page, err = s.service.ListLimitsPage(systemService.ID, app.ListFilters{}, nil)
	s.Require().NoError(err)
	s.Equal(created, page.Limits)
	_, err = s.service.GetLimit(systemService.ID, created[1].ID)
	s.ErrorIs(err, app.ErrForbidden)
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		System: true, UserID: userID, RoleID: app.ReaderRoleID,
	}))
	systemReader, err := s.authenticate(userID, domain.Scope{System: true})
	s.Require().NoError(err)
	_, err = s.service.GetLimit(systemReader.ID, created[0].ID)
	s.Require().NoError(err)
	_, err = s.service.GetLimit(systemReader.ID, "missing")
	s.ErrorIs(err, app.ErrNotFound)
	s.Require().NoError(s.service.DeleteLimit(system.ID, created[0].ID))
}
