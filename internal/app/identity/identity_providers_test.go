package identity_test

import (
	"encoding/json"
	"math/big"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (s *grantSuite) TestIdentityProviderRemoteOrderingNullableFieldsAndDetachedHints() {
	ttl := "18446744073709551616000000"
	created, err := s.service.CreateIdentityProvider(s.admin, "provider", map[string]any{
		"domain_id": app.DefaultDomainID, "remote_ids": []any{"z-remote", "a-remote"},
		"description": "literal +% description", "authorization_ttl": json.Number(ttl),
	})
	s.Require().NoError(err)
	s.False(created.Enabled)
	s.Equal([]string{"z-remote", "a-remote"}, created.RemoteIDs)
	s.Equal(ttl, created.AuthorizationTTL.String())
	created.RemoteIDs[0] = "caller"
	created.AuthorizationTTL.SetInt64(0)
	*created.Description = "caller"
	read, err := s.service.GetIdentityProvider(s.admin, "provider")
	s.Require().NoError(err)
	s.Equal([]string{"a-remote", "z-remote"}, read.RemoteIDs)
	s.Equal(ttl, read.AuthorizationTTL.String())
	s.Equal("literal +% description", *read.Description)
	updated, err := s.service.UpdateIdentityProvider(s.admin, read.ID, map[string]any{
		"enabled": true, "remote_ids": []any{"d-remote", "b-remote"}, "authorization_ttl": json.Number("1e3"),
	})
	s.Require().NoError(err)
	s.True(updated.Enabled)
	s.Equal([]string{"d-remote", "b-remote"}, updated.RemoteIDs)
	s.Equal(big.NewInt(1000), updated.AuthorizationTTL)
	updated, err = s.service.UpdateIdentityProvider(s.admin, read.ID, map[string]any{
		"remote_ids": nil, "description": nil, "authorization_ttl": nil,
	})
	s.Require().NoError(err)
	s.NotNil(updated.RemoteIDs)
	s.Empty(updated.RemoteIDs)
	s.Nil(updated.Description)
	s.Nil(updated.AuthorizationTTL)
}

func (s *grantSuite) TestIdentityProviderAutoDomainRollbackOnlyOnConflictsAndAtomicUpdates() {
	initialDomains := len(s.resources.ListDomains())
	first, err := s.service.CreateIdentityProvider(s.admin, "first", map[string]any{
		"remote_ids": []any{"shared-remote"},
	})
	s.Require().NoError(err)
	generated, found := s.resources.GetDomain(first.DomainID)
	s.Require().True(found)
	s.Equal(generated.ID, generated.Name)
	s.True(generated.Enabled)
	s.Equal("Auto generated federated domain for Identity Provider: first", *generated.Description)
	s.Len(s.resources.ListDomains(), initialDomains+1)
	_, err = s.service.CreateIdentityProvider(s.admin, "second", map[string]any{
		"remote_ids": []any{"shared-remote"},
	})
	s.ErrorIs(err, app.ErrConflict)
	s.Len(s.resources.ListDomains(), initialDomains+1)
	_, err = s.service.CreateIdentityProvider(s.admin, first.ID, map[string]any{})
	s.ErrorIs(err, app.ErrConflict)
	s.Len(s.resources.ListDomains(), initialDomains+1)
	_, err = s.service.CreateIdentityProvider(s.admin, "bad-boolean", map[string]any{"enabled": "true"})
	s.ErrorIs(err, app.ErrUnexpected)
	s.Len(s.resources.ListDomains(), initialDomains+2)
	invalidID := strings.Repeat("界", 65)
	_, err = s.service.CreateIdentityProvider(s.admin, invalidID, map[string]any{"enabled": "true"})
	s.ErrorIs(err, app.ErrValidation)
	s.Len(s.resources.ListDomains(), initialDomains+3)
	second, err := s.service.CreateIdentityProvider(s.admin, "second", map[string]any{
		"domain_id": app.DefaultDomainID, "remote_ids": []any{"available-remote"},
	})
	s.Require().NoError(err)
	_, err = s.service.UpdateIdentityProvider(s.admin, second.ID, map[string]any{
		"enabled": "false", "description": "partial", "remote_ids": []any{"shared-remote"},
	})
	s.ErrorIs(err, app.ErrUnexpected)
	_, err = s.service.UpdateIdentityProvider(s.admin, second.ID, map[string]any{
		"description": "partial", "remote_ids": []any{"shared-remote"},
	})
	s.ErrorIs(err, app.ErrConflict)
	unchanged, err := s.service.GetIdentityProvider(s.admin, second.ID)
	s.Require().NoError(err)
	s.Equal(second, unchanged)
	s.Require().NoError(s.service.DeleteIdentityProvider(s.admin, first.ID))
	_, found = s.resources.GetDomain(first.DomainID)
	s.True(found)
	reusable, err := s.service.UpdateIdentityProvider(s.admin, second.ID, map[string]any{
		"remote_ids": []any{"shared-remote"},
	})
	s.Require().NoError(err)
	s.Equal([]string{"shared-remote"}, reusable.RemoteIDs)
}

func (s *grantSuite) TestIdentityProviderListFilteringExactLimitsAndDisabledDomainManagement() {
	owner := s.createDomain("disabled-owner")
	_, err := s.service.UpdateDomain(s.admin, owner, map[string]any{"domain": map[string]any{"enabled": false}})
	s.Require().NoError(err)
	first, err := s.service.CreateIdentityProvider(s.admin, "a", map[string]any{"domain_id": owner})
	s.Require().NoError(err)
	_, err = s.service.CreateIdentityProvider(s.admin, "b", map[string]any{"domain_id": owner, "enabled": true})
	s.Require().NoError(err)
	one := 1
	filters := app.NewListFilters(map[string][]string{"enabled": {"false"}}, app.IdentityProviderListFilters...)
	page, err := s.service.ListIdentityProvidersPage(s.admin, filters, &one)
	s.Require().NoError(err)
	s.Equal([]domain.IdentityProvider{first}, page.IdentityProviders)
	s.False(page.Truncated)
	page, err = s.service.ListIdentityProvidersPage(s.admin, app.ListFilters{}, &one)
	s.Require().NoError(err)
	s.Len(page.IdentityProviders, 1)
	s.True(page.Truncated)
	zero := 0
	page, err = s.service.ListIdentityProvidersPage(s.admin, app.ListFilters{}, &zero)
	s.Require().NoError(err)
	s.Empty(page.IdentityProviders)
	s.True(page.Truncated)
	filters = app.NewListFilters(map[string][]string{"id": {"a", "b"}}, app.IdentityProviderListFilters...)
	page, err = s.service.ListIdentityProvidersPage(s.admin, filters, nil)
	s.Require().NoError(err)
	s.Empty(page.IdentityProviders)
	s.Require().NoError(s.service.DeleteDomain(s.admin, owner))
	s.Empty(s.resources.ListIdentityProviders())
}

func (s *grantSuite) TestFederationProtocolReferenceOrderingAndCascadeWithoutMappingForeignKey() {
	_, err := s.service.CreateMapping(s.admin, "mapping", mappingBody("1.0", "HTTP_USER"), nil)
	s.Require().NoError(err)
	_, err = s.service.CreateProtocol(s.admin, "missing-provider", "protocol", map[string]any{"mapping_id": "missing"})
	s.EqualError(err, "Invalid mapping id: missing")
	_, err = s.service.CreateProtocol(s.admin, "missing-provider", "protocol", map[string]any{"mapping_id": "mapping"})
	s.EqualError(err, "Could not find Identity Provider: missing-provider.")
	parent, err := s.service.CreateIdentityProvider(s.admin, "disabled-provider", map[string]any{})
	s.Require().NoError(err)
	s.False(parent.Enabled)
	attribute := "HTTP_REMOTE_ID"
	protocol, err := s.service.CreateProtocol(s.admin, parent.ID, "oidc", map[string]any{
		"mapping_id": "mapping", "remote_id_attribute": attribute,
	})
	s.Require().NoError(err)
	s.Equal(attribute, *protocol.RemoteIDAttribute)
	*protocol.RemoteIDAttribute = "caller"
	read, err := s.service.GetProtocol(s.admin, parent.ID, "oidc")
	s.Require().NoError(err)
	s.Equal(attribute, *read.RemoteIDAttribute)
	_, err = s.service.UpdateProtocol(s.admin, "missing-provider", "missing", map[string]any{
		"remote_id_attribute": "attribute-only",
	})
	s.ErrorIs(err, app.ErrUnexpected)
	_, err = s.service.UpdateProtocol(s.admin, "missing-provider", "missing", map[string]any{"mapping_id": "missing"})
	s.EqualError(err, "Invalid mapping id: missing")
	_, err = s.service.UpdateProtocol(s.admin, "missing-provider", "missing", map[string]any{"mapping_id": "mapping"})
	s.EqualError(err, "Could not find federated protocol missing for Identity Provider: missing-provider.")
	s.Require().NoError(s.service.DeleteMapping(s.admin, "mapping"))
	read, err = s.service.GetProtocol(s.admin, parent.ID, "oidc")
	s.Require().NoError(err)
	s.Equal("mapping", read.MappingID)
	missing, err := s.service.ListProtocols(s.admin, "missing-provider")
	s.Require().NoError(err)
	s.Empty(missing)
	_, err = s.service.UpdateDomain(s.admin, parent.DomainID, map[string]any{"domain": map[string]any{"enabled": false}})
	s.Require().NoError(err)
	s.Require().NoError(s.service.DeleteDomain(s.admin, parent.DomainID))
	_, err = s.service.GetIdentityProvider(s.admin, parent.ID)
	s.ErrorIs(err, app.ErrNotFound)
	_, err = s.service.GetProtocol(s.admin, parent.ID, "oidc")
	s.ErrorIs(err, app.ErrNotFound)
}

func (s *grantSuite) TestFederationProviderAndProtocolPoliciesAndReset() {
	system, err := s.service.IssueAdminToken(true)
	s.Require().NoError(err)
	parent, err := s.service.CreateIdentityProvider(system.ID, "provider", map[string]any{
		"domain_id": app.DefaultDomainID,
	})
	s.Require().NoError(err)
	_, err = s.service.CreateMapping(system.ID, "mapping", mappingBody("1.0", "HTTP_USER"), nil)
	s.Require().NoError(err)
	_, err = s.service.CreateProtocol(system.ID, parent.ID, "saml2", map[string]any{"mapping_id": "mapping"})
	s.Require().NoError(err)
	user := s.createUser("federation-reader", app.DefaultDomainID)
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		System: true, UserID: user, RoleID: app.ReaderRoleID,
	}))
	reader, err := s.authenticate(user, domain.Scope{System: true})
	s.Require().NoError(err)
	_, err = s.service.GetIdentityProvider(reader.ID, parent.ID)
	s.Require().NoError(err)
	_, err = s.service.ListIdentityProviders(reader.ID, app.ListFilters{})
	s.Require().NoError(err)
	_, err = s.service.GetProtocol(reader.ID, parent.ID, "saml2")
	s.Require().NoError(err)
	_, err = s.service.ListProtocols(reader.ID, "missing")
	s.Require().NoError(err)
	s.ErrorIs(s.service.DeleteProtocol(reader.ID, parent.ID, "saml2"), app.ErrForbidden)
	s.ErrorIs(s.service.DeleteIdentityProvider(reader.ID, parent.ID), app.ErrForbidden)
	unscoped, err := s.authenticate(user, domain.Scope{})
	s.Require().NoError(err)
	_, err = s.service.GetIdentityProvider(unscoped.ID, "missing")
	s.ErrorIs(err, app.ErrForbidden)
	_, err = s.service.GetProtocol(unscoped.ID, "missing", "missing")
	s.ErrorIs(err, app.ErrForbidden)
	s.service.Reset()
	s.Empty(s.resources.ListIdentityProviders())
	s.Empty(s.resources.ListProtocols(parent.ID))
}

func (s *grantSuite) TestIdentityProviderBooleanFilterConversionAndControllerFailures() {
	disabled, err := s.service.CreateIdentityProvider(s.admin, "disabled", map[string]any{
		"domain_id": app.DefaultDomainID,
	})
	s.Require().NoError(err)
	enabled, err := s.service.CreateIdentityProvider(s.admin, "enabled", map[string]any{
		"domain_id": app.DefaultDomainID, "enabled": true,
	})
	s.Require().NoError(err)
	for _, later := range []string{"unknown", ""} {
		filters := app.NewListFilters(map[string][]string{"enabled": {"true", later}}, app.IdentityProviderListFilters...)
		page, err := s.service.ListIdentityProvidersPage(s.admin, filters, nil)
		s.Require().NoError(err)
		s.Equal([]domain.IdentityProvider{enabled}, page.IdentityProviders)
	}
	filters := app.NewListFilters(map[string][]string{
		"enabled": {"false", "\x1cFALSE\x1f"},
	}, app.IdentityProviderListFilters...)
	page, err := s.service.ListIdentityProvidersPage(s.admin, filters, nil)
	s.Require().NoError(err)
	s.Equal([]domain.IdentityProvider{disabled}, page.IdentityProviders)
	for _, comparator := range []string{"contains", "startswith", "endswith"} {
		filters := app.NewListFilters(map[string][]string{
			"enabled__" + comparator: {"true"},
		}, app.IdentityProviderListFilters...)
		_, err = s.service.ListIdentityProvidersPage(s.admin, filters, nil)
		if comparator == "contains" {
			s.EqualError(err, "argument of type 'bool' is not iterable")
			s.ErrorIs(err, app.ErrValidation)
		} else {
			s.ErrorIs(err, app.ErrUnexpected)
		}
		filters = app.NewListFilters(map[string][]string{
			"id": {"absent"}, "enabled__" + comparator: {"true"},
		}, app.IdentityProviderListFilters...)
		page, err = s.service.ListIdentityProvidersPage(s.admin, filters, nil)
		s.Require().NoError(err)
		s.Empty(page.IdentityProviders)
	}
}

func (s *grantSuite) TestIdentityProviderExactIDFiltersUseUnicodeColumnLength() {
	id := strings.Repeat("界", 64)
	created, err := s.service.CreateIdentityProvider(s.admin, id, map[string]any{
		"domain_id": app.DefaultDomainID,
	})
	s.Require().NoError(err)
	filters := app.NewListFilters(map[string][]string{"id": {id}}, app.IdentityProviderListFilters...)
	page, err := s.service.ListIdentityProvidersPage(s.admin, filters, nil)
	s.Require().NoError(err)
	s.Equal([]domain.IdentityProvider{created}, page.IdentityProviders)
	filters = app.NewListFilters(map[string][]string{"id": {id + "界"}}, app.IdentityProviderListFilters...)
	page, err = s.service.ListIdentityProvidersPage(s.admin, filters, nil)
	s.Require().NoError(err)
	s.Empty(page.IdentityProviders)
}
