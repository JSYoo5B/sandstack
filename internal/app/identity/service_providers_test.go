package identity_test

import (
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func serviceProviderBody() map[string]any {
	return map[string]any{
		"auth_url": "https://auth.example/v3?literal=+%2F",
		"sp_url":   "https://sp.example/saml2",
	}
}

func (s *CatalogSuite) TestServiceProviderDefaultsLiveEndpointProjectionAndDetachedDescription() {
	body := serviceProviderBody()
	body["description"] = "literal +% description"
	created, err := s.service.CreateServiceProvider(s.admin, "provider", body)
	s.Require().NoError(err)
	s.False(created.Enabled)
	s.Equal("ss:mem:", created.RelayStatePrefix)
	s.Empty(s.service.EnabledServiceProviders())
	*created.Description = "caller"
	read, err := s.service.GetServiceProvider(s.admin, created.ID)
	s.Require().NoError(err)
	s.Equal("literal +% description", *read.Description)
	updated, err := s.service.UpdateServiceProvider(s.admin, created.ID, map[string]any{
		"enabled": true, "description": nil, "relay_state_prefix": "", "sp_url": "https://updated.example/saml2",
	})
	s.Require().NoError(err)
	s.Nil(updated.Description)
	s.Empty(updated.RelayStatePrefix)
	expected := []domain.ServiceProviderReference{{ID: updated.ID, AuthURL: updated.AuthURL, SPURL: updated.SPURL}}
	references := s.service.EnabledServiceProviders()
	s.Equal(expected, references)
	references[0].ID = "caller"
	s.Equal(expected, s.service.EnabledServiceProviders())
	_, err = s.service.ListServiceProviders(s.member, app.ListFilters{})
	s.ErrorIs(err, app.ErrForbidden)
	s.Require().NoError(s.service.DeleteServiceProvider(s.admin, created.ID))
	s.Empty(s.service.EnabledServiceProviders())
	s.Require().NoError(s.service.Validate(s.admin))
	_, err = s.service.GetServiceProvider(s.admin, created.ID)
	s.EqualError(err, "Could not find Service Provider: provider.")
}

func (s *CatalogSuite) TestServiceProviderModelBoundsAndFailedUpdatesAreAtomic() {
	id := strings.Repeat("界", 64)
	relay := strings.Repeat("界", 256)
	body := serviceProviderBody()
	body["relay_state_prefix"] = relay
	created, err := s.service.CreateServiceProvider(s.admin, id, body)
	s.Require().NoError(err)
	s.Equal(relay, created.RelayStatePrefix)
	_, err = s.service.CreateServiceProvider(s.admin, id, serviceProviderBody())
	s.ErrorIs(err, app.ErrConflict)
	_, err = s.service.UpdateServiceProvider(s.admin, id, map[string]any{
		"enabled": "true", "description": "partial", "auth_url": "https://partial.example/v3",
	})
	s.ErrorIs(err, app.ErrUnexpected)
	_, err = s.service.UpdateServiceProvider(s.admin, id, map[string]any{
		"relay_state_prefix": nil, "description": "partial",
	})
	s.ErrorIs(err, app.ErrUnexpected)
	_, err = s.service.UpdateServiceProvider(s.admin, id, map[string]any{
		"relay_state_prefix": relay + "界", "enabled": true,
	})
	s.ErrorIs(err, app.ErrValidation)
	current, err := s.service.GetServiceProvider(s.admin, id)
	s.Require().NoError(err)
	s.Equal(created, current)
	invalid := serviceProviderBody()
	invalid["enabled"] = "false"
	_, err = s.service.CreateServiceProvider(s.admin, "bad-enabled", invalid)
	s.ErrorIs(err, app.ErrUnexpected)
	invalid = serviceProviderBody()
	invalid["relay_state_prefix"] = nil
	_, err = s.service.CreateServiceProvider(s.admin, "bad-relay", invalid)
	s.ErrorIs(err, app.ErrUnexpected)
	_, err = s.service.CreateServiceProvider(s.admin, id+"界", serviceProviderBody())
	s.ErrorIs(err, app.ErrValidation)
	_, err = s.service.UpdateServiceProvider(s.admin, "missing", invalid)
	s.EqualError(err, "Could not find Service Provider: missing.")
	listed, err := s.service.ListServiceProviders(s.admin, app.ListFilters{})
	s.Require().NoError(err)
	s.Equal([]domain.ServiceProvider{created}, listed)
}

func (s *CatalogSuite) TestServiceProviderListLimitsFiltersAndBooleanControllerErrors() {
	first, err := s.service.CreateServiceProvider(s.admin, "first", serviceProviderBody())
	s.Require().NoError(err)
	_, err = s.service.CreateServiceProvider(s.admin, "second", serviceProviderBody())
	s.Require().NoError(err)
	enabledBody := serviceProviderBody()
	enabledBody["enabled"] = true
	_, err = s.service.CreateServiceProvider(s.admin, "enabled", enabledBody)
	s.Require().NoError(err)
	filters := app.NewListFilters(map[string][]string{
		"enabled": {"false", "\x1cFALSE\x1f"},
	}, app.ServiceProviderListFilters...)
	one, two := 1, 2
	page, err := s.service.ListServiceProvidersPage(s.admin, filters, &one)
	s.Require().NoError(err)
	s.Equal([]domain.ServiceProvider{first}, page.ServiceProviders)
	s.True(page.Truncated)
	page, err = s.service.ListServiceProvidersPage(s.admin, filters, &two)
	s.Require().NoError(err)
	s.Len(page.ServiceProviders, 2)
	s.False(page.Truncated)
	zero := 0
	page, err = s.service.ListServiceProvidersPage(s.admin, filters, &zero)
	s.Require().NoError(err)
	s.Empty(page.ServiceProviders)
	s.True(page.Truncated)
	filters = app.NewListFilters(map[string][]string{"enabled__contains": {"true"}}, app.ServiceProviderListFilters...)
	_, err = s.service.ListServiceProvidersPage(s.admin, filters, &zero)
	s.EqualError(err, "argument of type 'bool' is not iterable")
	filters = app.NewListFilters(map[string][]string{
		"id": {"missing"}, "enabled__contains": {"true"},
	}, app.ServiceProviderListFilters...)
	page, err = s.service.ListServiceProvidersPage(s.admin, filters, nil)
	s.Require().NoError(err)
	s.Empty(page.ServiceProviders)
}

func (s *grantSuite) TestServiceProviderPoliciesProjectionAndReset() {
	system, err := s.service.IssueAdminToken(true)
	s.Require().NoError(err)
	body := serviceProviderBody()
	body["enabled"] = true
	created, err := s.service.CreateServiceProvider(system.ID, "provider", body)
	s.Require().NoError(err)
	user := s.createUser("sp-reader", app.DefaultDomainID)
	project := s.createProject("sp-project", app.DefaultDomainID)
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		System: true, UserID: user, RoleID: app.ReaderRoleID,
	}))
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		ProjectID: project, UserID: user, RoleID: app.MemberRoleID,
	}))
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		DomainID: app.DefaultDomainID, UserID: user, RoleID: app.AdminRoleID,
	}))
	reader, err := s.authenticate(user, domain.Scope{System: true})
	s.Require().NoError(err)
	read, err := s.service.GetServiceProvider(reader.ID, created.ID)
	s.Require().NoError(err)
	s.Equal(created, read)
	listed, err := s.service.ListServiceProviders(reader.ID, app.ListFilters{})
	s.Require().NoError(err)
	s.Equal([]domain.ServiceProvider{created}, listed)
	s.ErrorIs(s.service.DeleteServiceProvider(reader.ID, created.ID), app.ErrForbidden)
	member, err := s.authenticate(user, domain.Scope{Project: domain.Selector{ID: project}})
	s.Require().NoError(err)
	domainAdmin, err := s.authenticate(user, domain.Scope{Domain: domain.Selector{ID: app.DefaultDomainID}})
	s.Require().NoError(err)
	unscoped, err := s.authenticate(user, domain.Scope{})
	s.Require().NoError(err)
	for _, actor := range []string{member.ID, domainAdmin.ID, unscoped.ID} {
		_, err = s.service.GetServiceProvider(actor, "missing")
		s.ErrorIs(err, app.ErrForbidden)
		_, err = s.service.CreateServiceProvider(actor, "forbidden", serviceProviderBody())
		s.ErrorIs(err, app.ErrForbidden)
	}
	s.Require().Len(s.service.EnabledServiceProviders(), 1)
	s.service.Reset()
	s.Empty(s.resources.ListServiceProviders())
	s.Empty(s.service.EnabledServiceProviders())
}
