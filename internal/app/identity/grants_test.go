package identity_test

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

const grantPassword = "grant-password"

type grantSuite struct {
	suite.Suite
	service   *app.Service
	resources *store.Resources
	admin     string
	sequence  int
}

func TestGrants(t *testing.T) {
	suite.Run(t, new(grantSuite))
}

func (s *grantSuite) SetupTest() {
	fixture, credentials := testIdentity()
	s.resources = store.NewResources()
	service, err := app.New(app.Bootstrap{
		AdminPassword: bootstrapAdminPassword, Fixture: fixture, FixturePassword: credentials.Password,
	}, time.Hour, time.Now, func() string { return "entropy" },
		s.resources, store.New(), store.NewApplicationCredentials(), bytes.NewReader(sequentialBytes(1024)))
	s.Require().NoError(err)
	s.sequence = 0
	s.service = service.WithResourceIDs(func() string {
		s.sequence++
		return fmt.Sprintf("generated-%02d", s.sequence)
	})
	admin, err := s.service.IssueAdminToken(false)
	s.Require().NoError(err)
	s.admin = admin.ID
}

func (s *grantSuite) createDomain(name string) string {
	created, err := s.service.CreateProject(s.admin, map[string]any{"project": map[string]any{
		"name": name, "is_domain": true,
	}})
	s.Require().NoError(err)
	return created.ID
}

func (s *grantSuite) createProject(name, domainID string) string {
	created, err := s.service.CreateProject(s.admin, map[string]any{"project": map[string]any{
		"name": name, "domain_id": domainID,
	}})
	s.Require().NoError(err)
	return created.ID
}

func (s *grantSuite) createUser(name, domainID string) string {
	created, err := s.service.CreateUser(s.admin, map[string]any{"user": map[string]any{
		"name": name, "domain_id": domainID, "password": grantPassword,
	}})
	s.Require().NoError(err)
	return created.ID
}

func (s *grantSuite) createGroup(name, domainID string) string {
	created, err := s.service.CreateGroup(s.admin, map[string]any{"group": map[string]any{
		"name": name, "domain_id": domainID,
	}})
	s.Require().NoError(err)
	return created.ID
}

func (s *grantSuite) createDomainRole(id, domainID string) string {
	s.Require().True(s.resources.CreateRole(domain.RoleRecord{ID: id, Name: id, DomainID: domainID}))
	return id
}

func (s *grantSuite) authenticate(userID string, scope domain.Scope) (domain.Token, error) {
	return s.service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: userID}, Password: grantPassword, Scope: scope,
	})
}

func (s *grantSuite) listedRoleIDs(grant app.Grant) []string {
	roles, err := s.service.ListGrants(s.admin, grant)
	s.Require().NoError(err)
	ids := make([]string, 0, len(roles))
	for _, role := range roles {
		ids = append(ids, role.ID)
	}
	return ids
}

func (s *grantSuite) TestProjectGrantsForUsersAndGroups() {
	project := s.createProject("granted", app.DefaultDomainID)
	user := s.createUser("granted-user", app.DefaultDomainID)
	group := s.createGroup("granted-group", app.DefaultDomainID)
	userGrant := app.Grant{ProjectID: project, UserID: user, RoleID: app.ReaderRoleID}
	groupGrant := app.Grant{ProjectID: project, GroupID: group, RoleID: app.MemberRoleID}

	s.Require().NoError(s.service.CreateGrant(s.admin, userGrant))
	s.Require().NoError(s.service.CreateGrant(s.admin, userGrant))
	s.Require().NoError(s.service.CreateGrant(s.admin, groupGrant))

	s.NoError(s.service.CheckGrant(s.admin, userGrant))
	s.NoError(s.service.CheckGrant(s.admin, groupGrant))
	s.Equal([]string{app.ReaderRoleID}, s.listedRoleIDs(app.Grant{ProjectID: project, UserID: user}))
	s.Equal([]string{app.MemberRoleID}, s.listedRoleIDs(app.Grant{ProjectID: project, GroupID: group}))
	missing := s.service.CheckGrant(s.admin, app.Grant{ProjectID: project, UserID: user, RoleID: app.AdminRoleID})
	s.ErrorIs(missing, app.ErrNotFound)
	s.EqualError(missing, "Could not find role assignment with role: "+app.AdminRoleID+", user or group: "+
		user+", project, domain, or system: "+project+".")
}

func (s *grantSuite) TestGroupGrantGivesMembersProjectTokens() {
	project := s.createProject("group-project", app.DefaultDomainID)
	user := s.createUser("group-member", app.DefaultDomainID)
	group := s.createGroup("project-group", app.DefaultDomainID)
	s.Require().NoError(s.service.AddGroupMember(s.admin, group, user))
	grant := app.Grant{ProjectID: project, GroupID: group, RoleID: app.MemberRoleID}
	s.Require().NoError(s.service.CreateGrant(s.admin, grant))
	token, err := s.authenticate(user, projectScope(domain.Selector{ID: project}))
	s.Require().NoError(err)

	revokeErr := s.service.RevokeGrant(s.admin, grant)

	s.Require().NoError(revokeErr)
	s.ErrorIs(s.service.Validate(token.ID), app.ErrInvalidToken)
	_, err = s.authenticate(user, projectScope(domain.Selector{ID: project}))
	s.ErrorIs(err, app.ErrNoProjectAccess)
}

func (s *grantSuite) TestRevokingOneOfSeveralRolesKeepsTheToken() {
	project := s.createProject("two-roles", app.DefaultDomainID)
	user := s.createUser("two-roles-user", app.DefaultDomainID)
	for _, role := range []string{app.ReaderRoleID, app.ManagerRoleID} {
		s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{ProjectID: project, UserID: user, RoleID: role}))
	}
	token, err := s.authenticate(user, projectScope(domain.Selector{ID: project}))
	s.Require().NoError(err)

	s.Require().NoError(s.service.RevokeGrant(s.admin,
		app.Grant{ProjectID: project, UserID: user, RoleID: app.ManagerRoleID}))

	s.Require().NoError(s.service.Validate(token.ID))
	details, err := getToken(s.service, s.admin, token.ID, false)
	s.Require().NoError(err)
	s.Equal([]string{app.ReaderRoleID}, roleIDs(details.Roles))
}

func (s *grantSuite) TestRevokingAGrantKeepsApplicationCredentials() {
	project := s.createProject("credential-project", app.DefaultDomainID)
	user := s.createUser("credential-user", app.DefaultDomainID)
	grant := app.Grant{ProjectID: project, UserID: user, RoleID: app.MemberRoleID}
	s.Require().NoError(s.service.CreateGrant(s.admin, grant))
	token, err := s.authenticate(user, projectScope(domain.Selector{ID: project}))
	s.Require().NoError(err)
	credential, secret, err := s.service.CreateApplicationCredential(token.ID, user,
		domain.ApplicationCredentialRequest{Name: "kept"})
	s.Require().NoError(err)

	s.Require().NoError(s.service.RevokeGrant(s.admin, grant))
	s.Require().NoError(s.service.CreateGrant(s.admin, grant))

	_, err = s.service.AuthenticateApplicationCredential(domain.ApplicationCredentialAuth{
		ID: credential.ID, Secret: secret,
	})
	s.NoError(err)
}

func (s *grantSuite) TestDomainGrantEnablesDomainScopedTokens() {
	domainID := s.createDomain("scoped-domain")
	user := s.createUser("domain-user", domainID)
	grant := app.Grant{DomainID: domainID, UserID: user, RoleID: app.ReaderRoleID}
	_, err := s.authenticate(user, domain.Scope{Domain: domain.Selector{ID: domainID}})
	s.Require().ErrorIs(err, app.ErrNoProjectAccess)

	s.Require().NoError(s.service.CreateGrant(s.admin, grant))
	token, err := s.authenticate(user, domain.Scope{Domain: domain.Selector{ID: domainID}})

	s.Require().NoError(err)
	s.Require().NotNil(token.Domain)
	s.Equal(domainID, token.Domain.ID)
	s.Equal([]string{app.ReaderRoleID}, roleIDs(token.Roles))
	s.Equal([]string{app.ReaderRoleID}, s.listedRoleIDs(app.Grant{DomainID: domainID, UserID: user}))
	domains, err := s.service.ListTokenDomains(token.ID)
	s.Require().NoError(err)
	s.Require().Len(domains, 1)
	s.Equal(domainID, domains[0].ID)

	s.Require().NoError(s.service.RevokeGrant(s.admin, grant))
	s.ErrorIs(s.service.Validate(token.ID), app.ErrInvalidToken)
}

func (s *grantSuite) TestDomainManagerDelegatesManagedRoles() {
	domainID := s.createDomain("managed-domain")
	project := s.createProject("managed-project", domainID)
	manager := s.createUser("domain-manager", domainID)
	member := s.createUser("domain-member", domainID)
	outsider := s.createUser("outsider", app.DefaultDomainID)
	s.Require().NoError(s.service.CreateGrant(s.admin,
		app.Grant{DomainID: domainID, UserID: manager, RoleID: app.ManagerRoleID}))
	token, err := s.authenticate(manager, domain.Scope{Domain: domain.Selector{ID: domainID}})
	s.Require().NoError(err)

	memberErr := s.service.CreateGrant(token.ID, app.Grant{ProjectID: project, UserID: member, RoleID: app.MemberRoleID})
	adminErr := s.service.CreateGrant(token.ID, app.Grant{ProjectID: project, UserID: member, RoleID: app.AdminRoleID})
	outsiderErr := s.service.CreateGrant(token.ID,
		app.Grant{ProjectID: project, UserID: outsider, RoleID: app.MemberRoleID})
	listed, listErr := s.service.ListGrants(token.ID, app.Grant{ProjectID: project, UserID: member})

	s.NoError(memberErr)
	s.ErrorIs(adminErr, app.ErrForbidden)
	s.EqualError(adminErr, "You are not authorized to perform the requested action: identity:create_grant.")
	s.ErrorIs(outsiderErr, app.ErrForbidden)
	s.Require().NoError(listErr)
	s.Len(listed, 1)
	s.NoError(s.service.RevokeGrant(token.ID, app.Grant{ProjectID: project, UserID: member, RoleID: app.MemberRoleID}))
}

func (s *grantSuite) TestDomainSpecificRolesMustMatchTheTargetDomain() {
	domainID := s.createDomain("role-domain")
	otherDomain := s.createDomain("other-domain")
	role := s.createDomainRole("domain-role", domainID)
	project := s.createProject("role-project", domainID)
	otherProject := s.createProject("other-project", otherDomain)
	user := s.createUser("role-user", domainID)

	projectErr := s.service.CreateGrant(s.admin, app.Grant{ProjectID: otherProject, UserID: user, RoleID: role})
	domainErr := s.service.CreateGrant(s.admin, app.Grant{DomainID: otherDomain, UserID: user, RoleID: role})
	systemErr := s.service.CreateGrant(s.admin, app.Grant{System: true, UserID: user, RoleID: role})
	matchErr := s.service.CreateGrant(s.admin, app.Grant{ProjectID: project, UserID: user, RoleID: role})
	inheritedErr := s.service.CreateGrant(s.admin,
		app.Grant{DomainID: otherDomain, UserID: user, RoleID: role, Inherited: true})

	s.ErrorIs(projectErr, app.ErrForbidden)
	s.EqualError(projectErr, "Project "+otherProject+" must be in the same domain as the role "+role+
		" being assigned.")
	s.EqualError(domainErr, "Domain "+otherDomain+" must be in the same domain as the role "+role+
		" being assigned.")
	s.ErrorIs(systemErr, app.ErrValidation)
	s.EqualError(systemErr, "Role "+role+" is a domain-specific role. Unable to use a domain-specific role "+
		"in a system assignment.")
	s.NoError(matchErr)
	s.ErrorIs(inheritedErr, app.ErrForbidden)
	s.Equal([]string{role}, s.listedRoleIDs(app.Grant{ProjectID: project, UserID: user}))
}

func (s *grantSuite) TestInheritedDomainGrantReachesEveryProject() {
	domainID := s.createDomain("inherit-domain")
	first := s.createProject("inherit-first", domainID)
	second := s.createProject("inherit-second", domainID)
	user := s.createUser("inherit-user", domainID)
	grant := app.Grant{DomainID: domainID, UserID: user, RoleID: app.MemberRoleID, Inherited: true}

	s.Require().NoError(s.service.CreateGrant(s.admin, grant))

	for _, project := range []string{first, second} {
		token, err := s.authenticate(user, projectScope(domain.Selector{ID: project}))
		s.Require().NoError(err, project)
		s.ElementsMatch([]string{app.MemberRoleID, app.ReaderRoleID}, roleIDs(token.Roles))
	}
	_, err := s.authenticate(user, domain.Scope{Domain: domain.Selector{ID: domainID}})
	s.ErrorIs(err, app.ErrNoProjectAccess)
	s.NoError(s.service.CheckGrant(s.admin, grant))
	s.Equal([]string{app.MemberRoleID}, s.listedRoleIDs(grant))
	s.Empty(s.listedRoleIDs(app.Grant{DomainID: domainID, UserID: user}))
	direct := grant
	direct.Inherited = false
	s.ErrorIs(s.service.CheckGrant(s.admin, direct), app.ErrNotFound)
}

func (s *grantSuite) TestInheritedProjectGrantReachesTheSubtreeOnly() {
	parent := s.createProject("inherit-parent", app.DefaultDomainID)
	child, err := s.service.CreateProject(s.admin, map[string]any{"project": map[string]any{
		"name": "inherit-child", "parent_id": parent,
	}})
	s.Require().NoError(err)
	user := s.createUser("subtree-user", app.DefaultDomainID)
	group := s.createGroup("subtree-group", app.DefaultDomainID)
	s.Require().NoError(s.service.AddGroupMember(s.admin, group, user))

	s.Require().NoError(s.service.CreateGrant(s.admin,
		app.Grant{ProjectID: parent, GroupID: group, RoleID: app.ReaderRoleID, Inherited: true}))

	_, childErr := s.authenticate(user, projectScope(domain.Selector{ID: child.ID}))
	_, parentErr := s.authenticate(user, projectScope(domain.Selector{ID: parent}))
	s.NoError(childErr)
	s.ErrorIs(parentErr, app.ErrNoProjectAccess)
}

func (s *grantSuite) TestInheritedGrantsEnforcePolicyBeforeLookups() {
	fixture, credentials := testIdentity()
	member, err := s.service.Authenticate(credentials)
	s.Require().NoError(err)
	missing := app.Grant{DomainID: "missing-domain", UserID: "missing-user", RoleID: "missing-role", Inherited: true}

	memberErr := s.service.CreateGrant(member.ID, missing)
	adminErr := s.service.CreateGrant(s.admin, missing)
	missingDomainErr := s.service.CreateGrant(s.admin,
		app.Grant{DomainID: "missing-domain", UserID: fixture.User.ID, RoleID: app.ReaderRoleID, Inherited: true})
	missingUserErr := s.service.CreateGrant(s.admin,
		app.Grant{DomainID: app.DefaultDomainID, UserID: "missing-user", RoleID: app.ReaderRoleID, Inherited: true})

	s.ErrorIs(memberErr, app.ErrForbidden)
	s.EqualError(adminErr, "Could not find role: missing-role.")
	s.EqualError(missingDomainErr, "Could not find domain: missing-domain.")
	s.NoError(missingUserErr)
}

func (s *grantSuite) TestDirectGrantsLookUpTargetsBeforePolicy() {
	fixture, credentials := testIdentity()
	member, err := s.service.Authenticate(credentials)
	s.Require().NoError(err)

	for name, test := range map[string]struct {
		grant   app.Grant
		message string
	}{
		"project role": {
			grant:   app.Grant{ProjectID: "missing-project", UserID: "missing-user", RoleID: "missing-role"},
			message: "Could not find role: missing-role.",
		},
		"project group": {
			grant:   app.Grant{ProjectID: "missing-project", GroupID: "missing-group", RoleID: app.ReaderRoleID},
			message: "Could not find group: missing-group.",
		},
		"domain first": {
			grant:   app.Grant{DomainID: "missing-domain", UserID: "missing-user", RoleID: "missing-role"},
			message: "Could not find domain: missing-domain.",
		},
		"system user": {
			grant:   app.Grant{System: true, UserID: "missing-user", RoleID: app.ReaderRoleID},
			message: "Could not find user: missing-user.",
		},
	} {
		s.Run(name, func() {
			err := s.service.CreateGrant(member.ID, test.grant)

			s.ErrorIs(err, app.ErrNotFound)
			s.EqualError(err, test.message)
		})
	}
	s.ErrorIs(s.service.CheckGrant(member.ID,
		app.Grant{ProjectID: fixture.Project.ID, UserID: fixture.User.ID, RoleID: app.MemberRoleID}),
		app.ErrForbidden)
}

func (s *grantSuite) TestRevokeAllowsMissingActors() {
	project := s.createProject("revoke-project", app.DefaultDomainID)

	err := s.service.RevokeGrant(s.admin, app.Grant{ProjectID: project, UserID: "gone", RoleID: app.ReaderRoleID})

	s.EqualError(err, "Could not find role assignment with role: "+app.ReaderRoleID+
		", user or group: gone, project, domain, or system: "+project+".")
}

func (s *grantSuite) TestSystemGrantsForUsersAndGroups() {
	user := s.createUser("system-user", app.DefaultDomainID)
	group := s.createGroup("system-group", app.DefaultDomainID)
	s.Require().NoError(s.service.AddGroupMember(s.admin, group, user))
	userGrant := app.Grant{System: true, UserID: user, RoleID: app.ReaderRoleID}
	groupGrant := app.Grant{System: true, GroupID: group, RoleID: app.MemberRoleID}
	userToken, err := s.authenticate(user, domain.Scope{})
	s.Require().NoError(err)

	s.Require().NoError(s.service.CreateGrant(s.admin, groupGrant))
	groupOnly, groupOnlyErr := s.service.HasSystemAccess(userToken.ID)
	s.Require().NoError(s.service.CreateGrant(s.admin, userGrant))
	access, accessErr := s.service.HasSystemAccess(userToken.ID)
	system, systemErr := s.authenticate(user, domain.Scope{System: true})

	s.Require().NoError(groupOnlyErr)
	s.False(groupOnly)
	s.Require().NoError(accessErr)
	s.True(access)
	s.Require().NoError(systemErr)
	s.True(system.System)
	s.ElementsMatch([]string{app.ReaderRoleID, app.MemberRoleID}, roleIDs(system.Roles))
	s.NoError(s.service.CheckGrant(s.admin, userGrant))
	s.Equal([]string{app.ReaderRoleID}, s.listedRoleIDs(app.Grant{System: true, UserID: user}))
	s.Equal([]string{app.MemberRoleID}, s.listedRoleIDs(app.Grant{System: true, GroupID: group}))

	s.Require().NoError(s.service.RevokeGrant(s.admin, userGrant))
	s.Require().NoError(s.service.RevokeGrant(s.admin, groupGrant))
	s.ErrorIs(s.service.Validate(system.ID), app.ErrInvalidToken)
	repeat := s.service.RevokeGrant(s.admin, userGrant)
	s.EqualError(repeat, "Could not find role assignment with role: "+app.ReaderRoleID+", user or group: "+
		user+", project, domain, or system: system.")
}

func (s *grantSuite) TestSystemGrantsNeedAdministratorsOrSystemReaders() {
	user := s.createUser("system-reader", app.DefaultDomainID)
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{System: true, UserID: user, RoleID: app.ReaderRoleID}))
	reader, err := s.authenticate(user, domain.Scope{System: true})
	s.Require().NoError(err)

	listed, listErr := s.service.ListGrants(reader.ID, app.Grant{System: true, UserID: user})
	createErr := s.service.CreateGrant(reader.ID, app.Grant{System: true, UserID: user, RoleID: app.MemberRoleID})

	s.Require().NoError(listErr)
	s.Len(listed, 1)
	s.ErrorIs(createErr, app.ErrForbidden)
	s.EqualError(createErr,
		"You are not authorized to perform the requested action: identity:create_system_grant_for_user.")
}

func TestGrantPolicyActions(t *testing.T) {
	user := app.Grant{System: true, UserID: "u"}
	group := app.Grant{System: true, GroupID: "g"}

	assert.Equal(t, "identity:check_grant", app.Grant{ProjectID: "p", UserID: "u"}.PolicyAction(app.GrantCheck))
	assert.Equal(t, "identity:list_system_grants_for_user", user.PolicyAction(app.GrantList))
	assert.Equal(t, "identity:revoke_system_grant_for_group", group.PolicyAction(app.GrantRevoke))
	require.Equal(t, "identity:create_system_grant_for_group", group.PolicyAction(app.GrantCreate))
}
