package identity_test

import (
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func federationAssociationGroup(provider, protocol, unique string) map[string]any {
	return map[string]any{"idp_id": provider, "protocols": []any{map[string]any{
		"protocol_id": protocol, "unique_id": unique,
	}}}
}

func (s *grantSuite) associationProvider(id, owner string) {
	_, err := s.service.CreateMapping(s.admin, "mapping-"+id, mappingBody("1.0", "HTTP_USER"), nil)
	s.Require().NoError(err)
	_, err = s.service.CreateIdentityProvider(s.admin, id, map[string]any{"domain_id": owner})
	s.Require().NoError(err)
	_, err = s.service.CreateProtocol(s.admin, id, "protocol", map[string]any{"mapping_id": "mapping-" + id})
	s.Require().NoError(err)
}

func (s *grantSuite) createAssociatedUser(name, owner string, groups []any) domain.UserRecord {
	created, err := s.service.CreateUser(s.admin, map[string]any{"user": map[string]any{
		"name": name, "domain_id": owner, "password": grantPassword, "federated": groups,
	}})
	s.Require().NoError(err)
	return created
}

func (s *grantSuite) TestUserFederatedCanonicalProjectionAndLocalPasswordNameSemantics() {
	s.associationProvider("provider-a", app.DefaultDomainID)
	s.associationProvider("provider-b", app.DefaultDomainID)
	created := s.createAssociatedUser("local-name", app.DefaultDomainID, []any{
		federationAssociationGroup("provider-a", "protocol", "first"),
		federationAssociationGroup("provider-b", "protocol", "second"),
		federationAssociationGroup("provider-a", "protocol", "third"),
	})
	s.Require().Len(created.Federated, 2)
	s.Equal("provider-a", created.Federated[0].IdentityProviderID)
	s.Equal([]domain.FederatedProtocolReference{
		{ProtocolID: "protocol", UniqueID: "first"}, {ProtocolID: "protocol", UniqueID: "third"},
	}, created.Federated[0].Protocols)
	created.Federated[0].Protocols[0].UniqueID = "caller"
	read, err := s.service.GetUser(s.admin, created.ID)
	s.Require().NoError(err)
	s.Equal("first", read.Federated[0].Protocols[0].UniqueID)
	raw, found := s.resources.GetUser(created.ID)
	s.Require().True(found)
	s.Nil(raw.Federated)
	authenticated, err := s.authenticate(created.ID, domain.Scope{})
	s.Require().NoError(err)
	s.Equal([]string{"password"}, authenticated.Methods)
	updated, err := s.service.UpdateUser(s.admin, created.ID, map[string]any{"user": map[string]any{
		"name": "display-only", "federated": []any{},
	}})
	s.Require().NoError(err)
	s.Equal("local-name", updated.Name)
	rows := s.resources.ListUserFederatedAssociations(created.ID)
	s.Equal("display-only", rows[0].DisplayName)
	s.Equal("local-name", rows[1].DisplayName)
	s.Require().NoError(s.service.ChangePassword(created.ID, grantPassword, "replacement-password"))
	rows = s.resources.ListUserFederatedAssociations(created.ID)
	s.Equal("display-only", rows[0].DisplayName)
	_, err = s.service.UpdateUser(s.admin, created.ID, map[string]any{"user": map[string]any{
		"description": "metadata-only patch also invokes the name setter",
	}})
	s.Require().NoError(err)
	rows = s.resources.ListUserFederatedAssociations(created.ID)
	s.Equal("local-name", rows[0].DisplayName)
	preserved, err := s.service.GetUser(s.admin, created.ID)
	s.Require().NoError(err)
	s.Len(preserved.Federated, 2)
	_, err = s.service.Authenticate(domain.Credentials{
		User: domain.Selector{Name: "local-name", DomainID: app.DefaultDomainID}, Password: "replacement-password",
	})
	s.Require().NoError(err)
	_, err = s.service.Authenticate(domain.Credentials{
		User: domain.Selector{Name: "display-only", DomainID: app.DefaultDomainID}, Password: "replacement-password",
	})
	s.ErrorIs(err, app.ErrInvalidCredentials)
}

func (s *grantSuite) TestUserFederatedCreateCommitsEachRowButValidatesAllReferencesFirst() {
	s.associationProvider("provider", app.DefaultDomainID)
	group := federationAssociationGroup("provider", "protocol", "duplicate")
	_, err := s.service.CreateUser(s.admin, map[string]any{"user": map[string]any{
		"name": "partial-duplicate", "domain_id": app.DefaultDomainID, "federated": []any{group, group},
	}})
	s.EqualError(err, "Conflict occurred attempting to store federated_user - Duplicate entry.")
	partial, found := s.resources.FindUser(app.DefaultDomainID, "partial-duplicate")
	s.Require().True(found)
	s.Len(s.resources.ListUserFederatedAssociations(partial.ID), 1)
	_, err = s.service.CreateUser(s.admin, map[string]any{"user": map[string]any{
		"name": "partial-length", "domain_id": app.DefaultDomainID, "federated": []any{
			federationAssociationGroup("provider", "protocol", "committed"),
			federationAssociationGroup("provider", "protocol", strings.Repeat("界", 256)),
		},
	}})
	s.ErrorIs(err, app.ErrValidation)
	s.Contains(err.Error(), "column unique_id(CHAR(255))")
	partial, found = s.resources.FindUser(app.DefaultDomainID, "partial-length")
	s.Require().True(found)
	s.Len(s.resources.ListUserFederatedAssociations(partial.ID), 1)
	before := len(s.resources.ListUsers())
	_, err = s.service.CreateUser(s.admin, map[string]any{"user": map[string]any{
		"name": "never-created", "domain_id": app.DefaultDomainID, "federated": []any{
			group, federationAssociationGroup("missing", "protocol", "unique"),
		},
	}})
	s.EqualError(err, "Could not find Identity Provider: missing")
	s.Len(s.resources.ListUsers(), before)
	_, found = s.resources.FindUser(app.DefaultDomainID, "never-created")
	s.False(found)
}

func (s *grantSuite) TestUserFederatedReplacementPartialCommitAndSuccessOnlyTokenRevocation() {
	s.associationProvider("provider", app.DefaultDomainID)
	occupied := s.createAssociatedUser("other-local", app.DefaultDomainID, []any{
		federationAssociationGroup("provider", "protocol", "occupied"),
	})
	target := s.createAssociatedUser("target-local", app.DefaultDomainID, []any{
		federationAssociationGroup("provider", "protocol", "old"),
	})
	token, err := s.authenticate(target.ID, domain.Scope{})
	s.Require().NoError(err)
	_, err = s.service.UpdateUser(s.admin, target.ID, map[string]any{"user": map[string]any{
		"name": "changed-local", "password": "committed-password", "federated": []any{
			federationAssociationGroup("provider", "protocol", "new-committed"),
			federationAssociationGroup("provider", "protocol", "occupied"),
		},
	}})
	s.ErrorIs(err, app.ErrConflict)
	current, err := s.service.GetUser(s.admin, target.ID)
	s.Require().NoError(err)
	s.Equal("changed-local", current.Name)
	rows := s.resources.ListUserFederatedAssociations(target.ID)
	s.Require().Len(rows, 1)
	s.Equal("new-committed", rows[0].UniqueID)
	s.Require().NoError(s.service.Validate(token.ID))
	_, err = s.service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: target.ID}, Password: "committed-password",
	})
	s.Require().NoError(err)
	_, err = s.authenticate(target.ID, domain.Scope{})
	s.ErrorIs(err, app.ErrInvalidCredentials)
	_, err = s.service.UpdateUser(s.admin, target.ID, map[string]any{"user": map[string]any{
		"name": occupied.Name, "federated": []any{federationAssociationGroup("provider", "protocol", "free")},
	}})
	s.ErrorIs(err, app.ErrConflict)
	current, err = s.service.GetUser(s.admin, target.ID)
	s.Require().NoError(err)
	s.Equal("changed-local", current.Name)
	s.Nil(current.Federated)
	s.Empty(s.resources.ListUserFederatedAssociations(target.ID))
	s.Len(s.resources.ListUserFederatedAssociations(occupied.ID), 1)
}

func (s *grantSuite) TestUserFederatedMissingReferencesPreserveOldLinksAndReplacementRenamesLocalUser() {
	s.associationProvider("provider", app.DefaultDomainID)
	target := s.createAssociatedUser("original", app.DefaultDomainID, []any{
		federationAssociationGroup("provider", "protocol", "old"),
	})
	_, err := s.service.UpdateUser(s.admin, target.ID, map[string]any{"user": map[string]any{
		"name": "must-not-change", "federated": []any{federationAssociationGroup("provider", "missing", "new")},
	}})
	s.EqualError(err, "Could not find federated protocol missing for Identity Provider: provider.")
	current, err := s.service.GetUser(s.admin, target.ID)
	s.Require().NoError(err)
	s.Equal(target, current)
	replaced, err := s.service.UpdateUser(s.admin, target.ID, map[string]any{"user": map[string]any{
		"name": "replacement-local", "federated": []any{federationAssociationGroup("provider", "protocol", "new")},
	}})
	s.Require().NoError(err)
	s.Equal("replacement-local", replaced.Name)
	s.Equal("new", replaced.Federated[0].Protocols[0].UniqueID)
	rows := s.resources.ListUserFederatedAssociations(target.ID)
	s.Equal("replacement-local", rows[0].DisplayName)
}

func (s *grantSuite) TestUserFederatedAssociationCascadesPreserveLocalUsersInOtherDomains() {
	s.associationProvider("provider", app.DefaultDomainID)
	owner := s.createDomain("user-domain")
	user := s.createAssociatedUser("local-user", owner, []any{
		federationAssociationGroup("provider", "protocol", "first"),
	})
	s.Require().NoError(s.service.DeleteProtocol(s.admin, "provider", "protocol"))
	s.Empty(s.resources.ListUserFederatedAssociations(user.ID))
	_, found := s.resources.GetUser(user.ID)
	s.True(found)
	_, err := s.service.CreateProtocol(s.admin, "provider", "protocol", map[string]any{"mapping_id": "mapping-provider"})
	s.Require().NoError(err)
	_, err = s.service.UpdateUser(s.admin, user.ID, map[string]any{"user": map[string]any{
		"federated": []any{federationAssociationGroup("provider", "protocol", "second")},
	}})
	s.Require().NoError(err)
	_, err = s.service.UpdateDomain(s.admin, owner, map[string]any{"domain": map[string]any{"enabled": false}})
	s.Require().NoError(err)
	s.Require().NoError(s.service.DeleteDomain(s.admin, owner))
	s.Empty(s.resources.ListUserFederatedAssociations(user.ID))
	providerOwner := s.createDomain("provider-domain")
	s.associationProvider("owned-provider", providerOwner)
	survivor := s.createAssociatedUser("survivor", app.DefaultDomainID, []any{
		federationAssociationGroup("owned-provider", "protocol", "survivor"),
	})
	_, err = s.service.UpdateDomain(s.admin, providerOwner, map[string]any{"domain": map[string]any{"enabled": false}})
	s.Require().NoError(err)
	s.Require().NoError(s.service.DeleteDomain(s.admin, providerOwner))
	s.Empty(s.resources.ListUserFederatedAssociations(survivor.ID))
	_, found = s.resources.GetUser(survivor.ID)
	s.True(found)
	_, err = s.authenticate(survivor.ID, domain.Scope{})
	s.Require().NoError(err)
	_, err = s.service.UpdateUser(s.admin, survivor.ID, map[string]any{"user": map[string]any{
		"federated": []any{federationAssociationGroup("provider", "protocol", "reset")},
	}})
	s.Require().NoError(err)
	s.service.Reset()
	s.Empty(s.resources.ListFederatedAssociations())
}
