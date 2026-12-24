package identity_test

import (
	"bytes"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

const (
	secondPassword  = "second-password"
	controlPassword = "control-password"
)

func newService(
	fixture domain.Fixture,
	password string,
	ttl time.Duration,
	now func() time.Time,
	generate func() string,
	tokens app.TokenStore,
	credentials app.ApplicationCredentialStore,
	entropy io.Reader,
) *app.Service {
	service, err := app.New(app.Bootstrap{Fixture: fixture, FixturePassword: password}, ttl, now, generate,
		store.NewResources(), tokens, credentials, entropy)
	if err != nil {
		panic(err)
	}
	return service
}

func testIdentity() (domain.Fixture, domain.Credentials) {
	fixture := domain.Fixture{
		User: domain.User{
			ID:     "user-id",
			Name:   "user",
			Domain: domain.Domain{ID: "users-id", Name: "users"},
		},
		Project: domain.Project{
			ID:     "project-id",
			Name:   "project",
			Domain: domain.Domain{ID: "projects-id", Name: "projects"},
		},
		Role: domain.Role{ID: app.MemberRoleID, Name: "member"},
	}
	return fixture, domain.Credentials{
		User:     domain.Selector{ID: fixture.User.ID},
		Scope:    domain.Scope{Project: domain.Selector{ID: fixture.Project.ID}},
		Password: "password",
	}
}

func projectScope(selector domain.Selector) domain.Scope {
	return domain.Scope{Project: selector}
}

var readerRole = domain.Role{ID: app.ReaderRoleID, Name: "reader"}

func tokenFixture(token domain.Token) domain.Fixture {
	fixture := domain.Fixture{User: token.User}
	if token.Project != nil {
		fixture.Project = *token.Project
	}
	if len(token.Roles) > 0 {
		fixture.Role = token.Roles[0]
	}
	return fixture
}

func projectIDs(projects []domain.ProjectRecord) []string {
	ids := make([]string, 0, len(projects))
	for _, project := range projects {
		ids = append(ids, project.ID)
	}
	return ids
}

func getToken(service *app.Service, caller, subject string, allowExpired bool) (domain.Token, error) {
	return service.GetToken(app.SubjectTokenRequest{
		Caller: caller, Subject: &subject, AllowExpired: allowExpired, Action: "identity:validate_token",
	})
}

func revokeToken(service *app.Service, caller, subject string, allowExpired, cascade bool) error {
	return service.RevokeToken(app.SubjectTokenRequest{
		Caller: caller, Subject: &subject, AllowExpired: allowExpired, Action: "identity:revoke_token",
	}, cascade)
}

func idSequence(ids ...string) func() string {
	return func() string {
		if len(ids) == 0 {
			return ""
		}
		next := ids[0]
		ids = ids[1:]
		return next
	}
}

func newMultiFixtureService(t *testing.T) (*app.Service, domain.Fixture, domain.Credentials, domain.Fixture) {
	t.Helper()
	return newMultiFixtureServiceAt(t, time.Now)
}

func newMultiFixtureServiceAt(
	t *testing.T, now func() time.Time,
) (*app.Service, domain.Fixture, domain.Credentials, domain.Fixture) {
	t.Helper()
	primary, credentials := testIdentity()
	service := newService(primary, credentials.Password, time.Hour, now,
		func() string { return "entropy" }, store.New(), store.NewApplicationCredentials(),
		bytes.NewReader(sequentialBytes(1024)),
	)
	second := createSecondFixture(t, service)
	return service, primary, credentials, second
}

func createSecondFixture(t *testing.T, service *app.Service) domain.Fixture {
	t.Helper()
	primary, _ := testIdentity()
	return createIdentity(t, service, "second-user", secondPassword, "second-project",
		primary.User.Domain, primary.Project.Domain, "second-project-id", "second-user-id")
}

func createIdentity(
	t *testing.T, service *app.Service, username, password, projectName string,
	userDomain, projectDomain domain.Domain, projectID, userID string,
) domain.Fixture {
	t.Helper()
	service.WithResourceIDs(idSequence(projectID, userID))
	admin, err := service.IssueAdminToken(false)
	require.NoError(t, err)
	project, err := service.CreateProject(admin.ID, map[string]any{"project": map[string]any{
		"name": projectName, "domain_id": projectDomain.ID,
	}})
	require.NoError(t, err)
	user, err := service.CreateUser(admin.ID, map[string]any{"user": map[string]any{
		"name": username, "domain_id": userDomain.ID, "password": password,
	}})
	require.NoError(t, err)
	member := domain.Role{ID: app.MemberRoleID, Name: "member"}
	require.NoError(t, service.CreateProjectUserGrant(admin.ID, app.ProjectUserGrant{
		ProjectID: project.ID, UserID: user.ID, RoleID: member.ID,
	}))
	return domain.Fixture{
		User:    domain.User{ID: user.ID, Name: user.Name, Domain: userDomain},
		Project: domain.Project{ID: project.ID, Name: project.Name, Domain: projectDomain},
		Role:    member,
	}
}
