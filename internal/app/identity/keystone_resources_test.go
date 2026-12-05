package identity_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

const bootstrapAdminPassword = "bootstrap-admin-password"

func newBootstrappedService(t *testing.T) (*app.Service, domain.Fixture, domain.Credentials) {
	t.Helper()
	fixture, credentials := testIdentity()
	service, err := app.New(app.Bootstrap{
		AdminPassword: bootstrapAdminPassword, Fixture: fixture, FixturePassword: credentials.Password,
	}, time.Hour, time.Now, func() string { return "entropy" },
		store.NewResources(), store.New(), store.NewApplicationCredentials(), nil)
	require.NoError(t, err)
	return service, fixture, credentials
}

func adminCredentials(scope domain.Scope) domain.Credentials {
	return domain.Credentials{
		User:     domain.Selector{Name: "admin", DomainName: "Default"},
		Scope:    scope,
		Password: bootstrapAdminPassword,
	}
}

func roleIDs(roles []domain.Role) []string {
	ids := make([]string, 0, len(roles))
	for _, role := range roles {
		ids = append(ids, role.ID)
	}
	return ids
}

func TestBootstrapAdminAuthenticatesWithProjectAndSystemScope(t *testing.T) {
	service, _, _ := newBootstrappedService(t)

	project, projectErr := service.Authenticate(adminCredentials(projectScope(domain.Selector{
		Name: "admin", DomainID: app.DefaultDomainID,
	})))
	system, systemErr := service.Authenticate(adminCredentials(domain.Scope{System: true}))

	require.NoError(t, projectErr)
	require.NotNil(t, project.Project)
	assert.Equal(t, app.AdminProjectID, project.Project.ID)
	assert.Equal(t, app.AdminUserID, project.User.ID)
	assert.ElementsMatch(t,
		[]string{app.AdminRoleID, app.ManagerRoleID, app.MemberRoleID, app.ReaderRoleID},
		roleIDs(project.Roles))
	require.NoError(t, systemErr)
	assert.Nil(t, system.Project)
	assert.True(t, system.System)
	assert.ElementsMatch(t,
		[]string{app.AdminRoleID, app.ManagerRoleID, app.MemberRoleID, app.ReaderRoleID},
		roleIDs(system.Roles))
	regions, regionsErr := service.ListRegions(project.ID, app.ListFilters{})
	require.NoError(t, regionsErr)
	assert.Equal(t, []domain.Region{{ID: app.BootstrapRegionID, Extra: domain.Attributes{}}}, regions)
}

func TestBootstrapAdminWithoutPasswordCannotAuthenticate(t *testing.T) {
	fixture, credentials := testIdentity()
	service := newService(fixture, credentials.Password, time.Hour, time.Now,
		func() string { return "entropy" }, store.New(), store.NewApplicationCredentials(), nil)

	_, err := service.Authenticate(adminCredentials(domain.Scope{System: true}))
	issued, issueErr := service.IssueAdminToken(true)

	assert.ErrorIs(t, err, app.ErrInvalidCredentials)
	require.NoError(t, issueErr)
	assert.NoError(t, service.Validate(issued.ID))
}

func TestMemberCannotCreateKeystoneResources(t *testing.T) {
	service, fixture, credentials := newBootstrappedService(t)
	token, err := service.Authenticate(credentials)
	require.NoError(t, err)

	_, projectErr := service.CreateProject(token.ID, map[string]any{"project": map[string]any{"name": "denied"}})
	_, userErr := service.CreateUser(token.ID, map[string]any{"user": map[string]any{"name": "denied"}})
	grantErr := service.CreateProjectUserGrant(token.ID, app.ProjectUserGrant{
		ProjectID: fixture.Project.ID, UserID: fixture.User.ID, RoleID: app.AdminRoleID,
	})

	for _, err := range []error{projectErr, userErr, grantErr} {
		assert.ErrorIs(t, err, app.ErrForbidden)
	}
	assert.EqualError(t, projectErr,
		"You are not authorized to perform the requested action: identity:create_project.")
	assert.EqualError(t, userErr, "You are not authorized to perform the requested action: identity:create_user.")
	assert.EqualError(t, grantErr, "You are not authorized to perform the requested action: identity:create_grant.")
}

func TestCreateProjectAndUserRejectDuplicates(t *testing.T) {
	service, fixture, _ := newBootstrappedService(t)
	service.WithResourceIDs(idSequence("duplicate-project-id", "duplicate-user-id"))
	admin, err := service.IssueAdminToken(false)
	require.NoError(t, err)

	_, projectErr := service.CreateProject(admin.ID, map[string]any{"project": map[string]any{
		"name": fixture.Project.Name, "domain_id": fixture.Project.Domain.ID,
	}})
	_, userErr := service.CreateUser(admin.ID, map[string]any{"user": map[string]any{
		"name": fixture.User.Name, "domain_id": fixture.User.Domain.ID,
	}})

	assert.ErrorIs(t, projectErr, app.ErrConflict)
	assert.ErrorIs(t, userErr, app.ErrConflict)
	assert.EqualError(t, userErr, "Conflict occurred attempting to store user - Duplicate entry found with name "+
		fixture.User.Name+" at domain ID "+fixture.User.Domain.ID+".")
}

func TestCreateUserRejectsUnknownDomain(t *testing.T) {
	service, _, _ := newBootstrappedService(t)
	admin, err := service.IssueAdminToken(false)
	require.NoError(t, err)

	_, createErr := service.CreateUser(admin.ID, map[string]any{"user": map[string]any{
		"name": "orphan", "domain_id": "missing-domain",
	}})

	assert.ErrorIs(t, createErr, app.ErrNotFound)
	assert.EqualError(t, createErr, "Could not find domain: missing-domain.")
}

func TestRemovingGrantInvalidatesDependentTokens(t *testing.T) {
	service, fixture, _ := newBootstrappedService(t)
	created := createIdentity(t, service, "granted", secondPassword, "granted-project",
		fixture.User.Domain, fixture.Project.Domain, "granted-project-id", "granted-user-id")
	token, err := service.Authenticate(domain.Credentials{
		User:     domain.Selector{ID: created.User.ID},
		Scope:    projectScope(domain.Selector{ID: created.Project.ID}),
		Password: secondPassword,
	})
	require.NoError(t, err)
	require.NoError(t, service.Validate(token.ID))
	admin, err := service.IssueAdminToken(false)
	require.NoError(t, err)
	grant := app.ProjectUserGrant{ProjectID: created.Project.ID, UserID: created.User.ID, RoleID: app.MemberRoleID}

	revokeErr := service.DeleteProjectUserGrant(admin.ID, grant)
	repeatErr := service.DeleteProjectUserGrant(admin.ID, grant)

	require.NoError(t, revokeErr)
	assert.ErrorIs(t, service.Validate(token.ID), app.ErrInvalidToken)
	assert.ErrorIs(t, repeatErr, app.ErrNotFound)
	assert.EqualError(t, repeatErr, "Could not find role assignment with role: "+app.MemberRoleID+
		", user or group: "+created.User.ID+", project, domain, or system: "+created.Project.ID+".")
}

func TestDeletingUserInvalidatesItsTokens(t *testing.T) {
	service, fixture, _ := newBootstrappedService(t)
	created := createIdentity(t, service, "deleted", secondPassword, "deleted-project",
		fixture.User.Domain, fixture.Project.Domain, "deleted-project-id", "deleted-user-id")
	token, err := service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: created.User.ID}, Password: secondPassword,
	})
	require.NoError(t, err)
	admin, err := service.IssueAdminToken(false)
	require.NoError(t, err)

	require.NoError(t, service.DeleteUser(admin.ID, created.User.ID))

	assert.ErrorIs(t, service.Validate(token.ID), app.ErrInvalidToken)
	_, getErr := service.GetUser(admin.ID, created.User.ID)
	assert.ErrorIs(t, getErr, app.ErrNotFound)
}

func TestResetDiscardsRuntimeResourcesAndRerunsBootstrap(t *testing.T) {
	service, fixture, credentials := newBootstrappedService(t)
	created := createIdentity(t, service, "runtime", secondPassword, "runtime-project",
		fixture.User.Domain, fixture.Project.Domain, "runtime-project-id", "runtime-user-id")
	admin, err := service.IssueAdminToken(false)
	require.NoError(t, err)

	service.Reset()

	assert.ErrorIs(t, service.Validate(admin.ID), app.ErrInvalidToken)
	assert.False(t, service.HasProject(created.Project.ID))
	assert.True(t, service.HasProject(fixture.Project.ID))
	assert.True(t, service.HasProject(app.AdminProjectID))
	_, primaryErr := service.Authenticate(credentials)
	assert.NoError(t, primaryErr)
	_, adminErr := service.Authenticate(adminCredentials(domain.Scope{System: true}))
	assert.NoError(t, adminErr)
}
