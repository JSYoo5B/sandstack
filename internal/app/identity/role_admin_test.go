package identity_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

type roleAdminSuite struct {
	suite.Suite
	service     *app.Service
	resources   *store.Resources
	appCreds    *store.ApplicationCredentials
	fixture     domain.Fixture
	credentials domain.Credentials
	admin       string
}

func TestRoleAdministration(t *testing.T) {
	suite.Run(t, new(roleAdminSuite))
}

func (s *roleAdminSuite) SetupTest() {
	s.fixture, s.credentials = testIdentity()
	s.resources = store.NewResources()
	s.appCreds = store.NewApplicationCredentials()
	service, err := app.New(app.Bootstrap{Fixture: s.fixture, FixturePassword: s.credentials.Password},
		time.Hour, time.Now, func() string { return "entropy" },
		s.resources, store.New(), s.appCreds, bytes.NewReader(sequentialBytes(1024)))
	s.Require().NoError(err)
	s.service = service.WithResourceIDs(idSequence("role-1", "role-2", "role-3", "role-4", "role-5"))
	admin, err := s.service.IssueAdminToken(false)
	s.Require().NoError(err)
	s.admin = admin.ID
}

func (s *roleAdminSuite) createRole(body map[string]any) domain.RoleRecord {
	s.T().Helper()
	role, err := s.service.CreateRole(s.admin, map[string]any{"role": body})
	s.Require().NoError(err)
	return role
}

func (s *roleAdminSuite) memberToken() string {
	s.T().Helper()
	token, err := s.service.Authenticate(s.credentials)
	s.Require().NoError(err)
	return token.ID
}

func (s *roleAdminSuite) domainManagerToken() string {
	s.T().Helper()
	s.Require().True(s.resources.AddAssignment(domain.Assignment{
		RoleID: app.ManagerRoleID, ActorKind: domain.ActorUser, ActorID: s.fixture.User.ID,
		TargetKind: domain.TargetDomain, TargetID: s.fixture.User.Domain.ID,
	}))
	credentials := s.credentials
	credentials.Scope = domain.Scope{Domain: domain.Selector{ID: s.fixture.User.Domain.ID}}
	token, err := s.service.Authenticate(credentials)
	s.Require().NoError(err)
	return token.ID
}

func roleNames(roles []domain.RoleRecord) []string {
	names := make([]string, 0, len(roles))
	for _, role := range roles {
		names = append(names, role.Name)
	}
	return names
}

func (s *roleAdminSuite) TestCreateStoresGlobalAndDomainRoles() {
	description := "custom"

	global := s.createRole(map[string]any{
		"name": "observer", "description": description, "options": map[string]any{"immutable": nil},
		"id": "ignored", "extra": "ignored", "custom-key": "value",
	})
	scoped := s.createRole(map[string]any{"name": "observer", "domain_id": s.fixture.User.Domain.ID})

	assert.Equal(s.T(), domain.RoleRecord{
		ID: "role-1", Name: "observer", Description: &description,
		Options: domain.Attributes{}, Extra: domain.Attributes{"custom_key": "value"},
	}, global)
	assert.Equal(s.T(), "role-2", scoped.ID)
	assert.Equal(s.T(), s.fixture.User.Domain.ID, scoped.DomainID)
	assert.Nil(s.T(), scoped.Description)
}

func (s *roleAdminSuite) TestCreateRejectsDuplicateNamesWithinANamespace() {
	s.createRole(map[string]any{"name": "observer"})
	s.createRole(map[string]any{"name": "observer", "domain_id": "default"})

	_, global := s.service.CreateRole(s.admin, map[string]any{"role": map[string]any{"name": "observer"}})
	_, scoped := s.service.CreateRole(s.admin, map[string]any{"role": map[string]any{
		"name": "observer", "domain_id": "default",
	}})

	assert.EqualError(s.T(), global,
		"Conflict occurred attempting to store role - Duplicate entry found with name observer.")
	assert.EqualError(s.T(), scoped, "Conflict occurred attempting to store role - "+
		"Duplicate entry found with name observer at domain ID default.")
}

func (s *roleAdminSuite) TestCreateRequiresAdministrator() {
	member := s.memberToken()

	_, global := s.service.CreateRole(member, map[string]any{"role": map[string]any{"name": "x"}})
	_, scoped := s.service.CreateRole(member, map[string]any{"role": map[string]any{
		"name": "x", "domain_id": "default",
	}})

	assert.EqualError(s.T(), global, "You are not authorized to perform the requested action: identity:create_role.")
	assert.EqualError(s.T(), scoped,
		"You are not authorized to perform the requested action: identity:create_domain_role.")
}

func (s *roleAdminSuite) TestListSeparatesGlobalAndDomainRoles() {
	s.createRole(map[string]any{"name": "Observer"})
	s.createRole(map[string]any{"name": "auditor", "domain_id": "default"})

	global, _, globalErr := s.service.ListRoles(s.admin, app.RoleListRequest{})
	scoped, _, scopedErr := s.service.ListRoles(s.admin, app.RoleListRequest{
		DomainScoped: true,
		Filters:      []app.RoleQueryFilter{{Attribute: "domain_id", Comparator: "equals", Value: "default"}},
	})
	named, _, namedErr := s.service.ListRoles(s.admin, app.RoleListRequest{
		Filters: []app.RoleQueryFilter{{Attribute: "name", Comparator: "equals", Value: "member"}},
	})
	inexact, _, inexactErr := s.service.ListRoles(s.admin, app.RoleListRequest{
		Filters: []app.RoleQueryFilter{{Attribute: "name", Comparator: "startswith", Value: "obs"}},
	})
	_, _, unmatchable := s.service.ListRoles(s.admin, app.RoleListRequest{
		Filters: []app.RoleQueryFilter{{
			Attribute: "domain_id", Comparator: "contains", Value: "x", CaseSensitive: true,
		}},
	})

	require.NoError(s.T(), globalErr)
	assert.Equal(s.T(), []string{"reader", "member", "manager", "admin", "service", "Observer"},
		roleNames(global))
	require.NoError(s.T(), scopedErr)
	assert.Equal(s.T(), []string{"auditor"}, roleNames(scoped))
	require.NoError(s.T(), namedErr)
	assert.Equal(s.T(), []string{"member"}, roleNames(named))
	require.NoError(s.T(), inexactErr)
	assert.Equal(s.T(), []string{"Observer"}, roleNames(inexact))
	assert.ErrorIs(s.T(), unmatchable, app.ErrUnexpected)
}

func (s *roleAdminSuite) TestListPolicyAdmitsDomainManagersOnlyForGlobalRoles() {
	manager := s.domainManagerToken()
	member := s.memberToken()

	_, _, globalErr := s.service.ListRoles(manager, app.RoleListRequest{})
	_, _, domainErr := s.service.ListRoles(manager, app.RoleListRequest{DomainScoped: true})
	_, _, memberErr := s.service.ListRoles(member, app.RoleListRequest{})

	assert.NoError(s.T(), globalErr)
	assert.EqualError(s.T(), domainErr,
		"You are not authorized to perform the requested action: identity:list_domain_roles.")
	assert.EqualError(s.T(), memberErr, "You are not authorized to perform the requested action: identity:list_roles.")
}

func (s *roleAdminSuite) TestGetRoleLetsDomainManagersReadManagedRoles() {
	scoped := s.createRole(map[string]any{"name": "auditor", "domain_id": "default"})
	manager := s.domainManagerToken()

	member, memberErr := s.service.GetRole(manager, app.MemberRoleID)
	_, adminErr := s.service.GetRole(manager, app.AdminRoleID)
	_, scopedErr := s.service.GetRole(manager, scoped.ID)
	_, missingErr := s.service.GetRole(manager, "missing")

	require.NoError(s.T(), memberErr)
	assert.Equal(s.T(), "member", member.Name)
	assert.EqualError(s.T(), adminErr, "You are not authorized to perform the requested action: identity:get_role.")
	assert.EqualError(s.T(), scopedErr,
		"You are not authorized to perform the requested action: identity:get_domain_role.")
	assert.EqualError(s.T(), missingErr, "Could not find role: missing.")
}

func (s *roleAdminSuite) TestImmutableRolesRefuseChangesUntilMadeMutable() {
	_, renamed := s.service.UpdateRole(s.admin, app.ReaderRoleID, map[string]any{"role": map[string]any{
		"name": "viewer",
	}})
	_, mixed := s.service.UpdateRole(s.admin, app.ReaderRoleID, map[string]any{"role": map[string]any{
		"name": "viewer", "options": map[string]any{"immutable": false},
	}})
	deleteErr := s.service.DeleteRole(s.admin, app.ReaderRoleID)
	mutable, mutableErr := s.service.UpdateRole(s.admin, app.ReaderRoleID, map[string]any{"role": map[string]any{
		"options": map[string]any{"immutable": false},
	}})
	cleared, clearedErr := s.service.UpdateRole(s.admin, app.ReaderRoleID, map[string]any{"role": map[string]any{
		"options": map[string]any{"immutable": nil}, "description": "read only",
	}})

	refusal := "Unable to update immutable role resource: `" + app.ReaderRoleID +
		". Set resource option \"immutable\" to false first."
	assert.EqualError(s.T(), renamed, refusal)
	assert.EqualError(s.T(), mixed, refusal)
	assert.ErrorIs(s.T(), renamed, app.ErrForbidden)
	assert.EqualError(s.T(), deleteErr, "Unable to delete immutable role resource: `"+app.ReaderRoleID+
		". Set resource option \"immutable\" to false first.")
	require.NoError(s.T(), mutableErr)
	assert.Equal(s.T(), domain.Attributes{"immutable": false}, mutable.Options)
	require.NoError(s.T(), clearedErr)
	assert.Equal(s.T(), domain.Attributes{}, cleared.Options)
	require.NotNil(s.T(), cleared.Description)
	assert.Equal(s.T(), "read only", *cleared.Description)
}

func (s *roleAdminSuite) TestUpdateRejectsIDAndDomainChangesAndDuplicateNames() {
	role := s.createRole(map[string]any{"name": "observer"})
	s.createRole(map[string]any{"name": "auditor"})

	_, idErr := s.service.UpdateRole(s.admin, role.ID, map[string]any{"role": map[string]any{"id": "other"}})
	_, domainErr := s.service.UpdateRole(s.admin, role.ID, map[string]any{"role": map[string]any{
		"domain_id": "default",
	}})
	_, conflict := s.service.UpdateRole(s.admin, role.ID, map[string]any{"role": map[string]any{"name": "auditor"}})
	updated, err := s.service.UpdateRole(s.admin, role.ID, map[string]any{"role": map[string]any{
		"id": role.ID, "domain_id": nil, "name": "watcher", "color": "blue",
	}})

	assert.EqualError(s.T(), idErr, "Cannot change ID")
	assert.EqualError(s.T(), domainErr, "Update of `domain_id` is not allowed.")
	assert.EqualError(s.T(), conflict,
		"Conflict occurred attempting to store role - Duplicate entry found with name auditor.")
	require.NoError(s.T(), err)
	assert.Equal(s.T(), "watcher", updated.Name)
	assert.Equal(s.T(), domain.Attributes{"color": "blue"}, updated.Extra)
}

func (s *roleAdminSuite) TestImpliedRolesFollowKeystoneRules() {
	observer := s.createRole(map[string]any{"name": "observer"})
	scoped := s.createRole(map[string]any{"name": "auditor", "domain_id": "default"})
	scopedAdmin := s.createRole(map[string]any{"name": "admin", "domain_id": "default"})

	created, createErr := s.service.CreateImpliedRole(s.admin, observer.ID, app.ReaderRoleID)
	_, duplicate := s.service.CreateImpliedRole(s.admin, observer.ID, app.ReaderRoleID)
	_, prohibited := s.service.CreateImpliedRole(s.admin, observer.ID, app.AdminRoleID)
	_, prohibitedScoped := s.service.CreateImpliedRole(s.admin, scoped.ID, scopedAdmin.ID)
	_, globalToDomain := s.service.CreateImpliedRole(s.admin, observer.ID, scoped.ID)
	_, domainToGlobalErr := s.service.CreateImpliedRole(s.admin, scoped.ID, app.ReaderRoleID)
	_, missing := s.service.CreateImpliedRole(s.admin, observer.ID, "missing")

	require.NoError(s.T(), createErr)
	assert.Equal(s.T(), observer.ID, created.Prior.ID)
	assert.Equal(s.T(), []string{"reader"}, roleNames(created.Implies))
	assert.EqualError(s.T(), duplicate, "Conflict occurred attempting to store implied_role - Duplicate entry.")
	assert.EqualError(s.T(), prohibited, app.AdminRoleID+" cannot be an implied roles.")
	assert.ErrorIs(s.T(), prohibited, app.ErrForbidden)
	assert.EqualError(s.T(), prohibitedScoped, scopedAdmin.ID+" cannot be an implied roles.")
	assert.EqualError(s.T(), globalToDomain, scoped.ID+" cannot be an implied roles.")
	assert.NoError(s.T(), domainToGlobalErr)
	assert.EqualError(s.T(), missing, "Could not find role: missing.")
}

func (s *roleAdminSuite) TestImpliedRoleReadsAndDeletes() {
	observer := s.createRole(map[string]any{"name": "observer"})
	_, err := s.service.CreateImpliedRole(s.admin, observer.ID, app.ReaderRoleID)
	require.NoError(s.T(), err)
	member := s.memberToken()

	listed, listErr := s.service.ListImpliedRoles(s.admin, observer.ID)
	got, getErr := s.service.GetImpliedRole(s.admin, observer.ID, app.ReaderRoleID)
	checkErr := s.service.CheckImpliedRole(s.admin, observer.ID, app.ReaderRoleID)
	_, absent := s.service.GetImpliedRole(s.admin, observer.ID, app.MemberRoleID)
	_, forbidden := s.service.ListImpliedRoles(member, observer.ID)
	_, unknownPrior := s.service.ListImpliedRoles(member, "missing")
	inferences, inferenceErr := s.service.ListRoleInferences(s.admin)
	deleteErr := s.service.DeleteImpliedRole(s.admin, observer.ID, app.ReaderRoleID)
	deletedAgain := s.service.DeleteImpliedRole(s.admin, observer.ID, app.ReaderRoleID)

	require.NoError(s.T(), listErr)
	assert.Equal(s.T(), []string{"reader"}, roleNames(listed.Implies))
	require.NoError(s.T(), getErr)
	assert.Equal(s.T(), "observer", got.Prior.Name)
	assert.NoError(s.T(), checkErr)
	assert.EqualError(s.T(), absent, observer.ID+" does not imply "+app.MemberRoleID+".")
	assert.ErrorIs(s.T(), absent, app.ErrNotFound)
	assert.EqualError(s.T(), forbidden,
		"You are not authorized to perform the requested action: identity:list_implied_roles.")
	assert.EqualError(s.T(), unknownPrior, "Could not find role: missing.")
	require.NoError(s.T(), inferenceErr)
	priors := map[string][]string{}
	for _, inference := range inferences {
		priors[inference.Prior.Name] = roleNames(inference.Implies)
	}
	assert.Equal(s.T(), map[string][]string{
		"member": {"reader"}, "manager": {"member"}, "admin": {"manager"}, "observer": {"reader"},
	}, priors)
	assert.NoError(s.T(), deleteErr)
	assert.EqualError(s.T(), deletedAgain, observer.ID+" does not imply "+app.ReaderRoleID+".")
}

func (s *roleAdminSuite) TestImplicationsChangeTokenRoles() {
	observer := s.createRole(map[string]any{"name": "observer"})
	_, err := s.service.CreateImpliedRole(s.admin, app.ReaderRoleID, observer.ID)
	require.NoError(s.T(), err)

	expanded, expandedErr := s.service.Authenticate(s.credentials)
	require.NoError(s.T(), s.service.DeleteImpliedRole(s.admin, app.ReaderRoleID, observer.ID))
	reduced, reducedErr := s.service.Authenticate(s.credentials)

	require.NoError(s.T(), expandedErr)
	assert.Contains(s.T(), roleIDs(expanded.Roles), observer.ID)
	require.NoError(s.T(), reducedErr)
	assert.NotContains(s.T(), roleIDs(reduced.Roles), observer.ID)
}

func (s *roleAdminSuite) TestDeleteRoleCascadesToAssignmentsImplicationsAndCredentials() {
	observer := s.createRole(map[string]any{"name": "observer"})
	_, err := s.service.CreateImpliedRole(s.admin, observer.ID, app.ReaderRoleID)
	require.NoError(s.T(), err)
	require.NoError(s.T(), s.service.CreateProjectUserGrant(s.admin, app.ProjectUserGrant{
		ProjectID: s.fixture.Project.ID, UserID: s.fixture.User.ID, RoleID: observer.ID,
	}))
	require.NoError(s.T(), s.service.DeleteProjectUserGrant(s.admin, app.ProjectUserGrant{
		ProjectID: s.fixture.Project.ID, UserID: s.fixture.User.ID, RoleID: app.MemberRoleID,
	}))
	token := s.memberToken()
	credential, _, err := s.service.CreateApplicationCredential(token, s.fixture.User.ID,
		domain.ApplicationCredentialRequest{Name: "observer"})
	require.NoError(s.T(), err)

	deleteErr := s.service.DeleteRole(s.admin, observer.ID)

	require.NoError(s.T(), deleteErr)
	assert.ErrorIs(s.T(), s.service.Validate(token), app.ErrInvalidToken)
	_, found := s.resources.GetRole(observer.ID)
	assert.False(s.T(), found)
	assert.Empty(s.T(), s.resources.ListImpliedRoles(observer.ID))
	assert.False(s.T(), s.resources.HasAssignment(domain.Assignment{
		RoleID: observer.ID, ActorKind: domain.ActorUser, ActorID: s.fixture.User.ID,
		TargetKind: domain.TargetProject, TargetID: s.fixture.Project.ID,
	}))
	_, credentialFound := s.appCreds.Get(credential.ID)
	assert.False(s.T(), credentialFound)
	assert.EqualError(s.T(), s.service.DeleteRole(s.admin, observer.ID), "Could not find role: "+observer.ID+".")
}
