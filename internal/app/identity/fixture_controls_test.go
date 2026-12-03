package identity_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

const controlPassword = "control-password"

var controlRequest = app.FixtureRequest{
	Username: "control-user", Password: controlPassword, ProjectName: "control-project",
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

func newFixtureControlService(t *testing.T, ids func() string) (*app.Service, domain.Fixture, domain.Fixture) {
	t.Helper()
	service, primary, _, second := newMultiFixtureService(t)
	return service.WithFixtureIDs(ids), primary, second
}

func controlCredentials(fixture domain.Fixture) domain.Credentials {
	return domain.Credentials{
		User:     domain.Selector{Name: fixture.User.Name, DomainID: fixture.User.Domain.ID},
		Project:  domain.Selector{Name: fixture.Project.Name, DomainID: fixture.Project.Domain.ID},
		Password: controlPassword,
	}
}

func TestCreateFixtureAuthenticatesWithItsOwnProject(t *testing.T) {
	service, primary, _ := newFixtureControlService(t, idSequence("control-user-id", "control-project-id"))

	fixture, err := service.CreateFixture(controlRequest)

	require.NoError(t, err)
	assert.Equal(t, domain.Fixture{
		User:    domain.User{ID: "control-user-id", Name: "control-user", Domain: primary.User.Domain},
		Project: domain.Project{ID: "control-project-id", Name: "control-project", Domain: primary.Project.Domain},
		Role:    primary.Role,
	}, fixture)
	token, err := service.Authenticate(controlCredentials(fixture))
	require.NoError(t, err)
	assert.Equal(t, fixture, token.Fixture)
	projectID, err := service.ProjectForToken(token.ID)
	require.NoError(t, err)
	assert.Equal(t, fixture.Project.ID, projectID)
	projects, err := service.ListTokenProjects(token.ID)
	require.NoError(t, err)
	assert.Equal(t, []domain.Project{fixture.Project}, projects)
	assert.True(t, service.HasProject(fixture.Project.ID))
	_, err = service.Authenticate(domain.Credentials{
		User:     domain.Selector{ID: fixture.User.ID},
		Project:  domain.Selector{ID: primary.Project.ID},
		Password: controlPassword,
	})
	assert.ErrorIs(t, err, app.ErrNoProjectAccess)
}

func TestCreateFixtureRejectsInvalidAndDuplicateRequests(t *testing.T) {
	request := func(username, secret, project string) app.FixtureRequest {
		return app.FixtureRequest{Username: username, Password: secret, ProjectName: project}
	}
	tests := map[string]struct {
		request app.FixtureRequest
		err     error
	}{
		"blank username":      {request(" ", "p", "p"), app.ErrInvalidFixture},
		"missing password":    {request("u", "", "p"), app.ErrInvalidFixture},
		"blank project":       {request("u", "p", "\t"), app.ErrInvalidFixture},
		"primary username":    {request("user", "p", "p"), app.ErrFixtureUserExists},
		"configured username": {request("second-user", "p", "p"), app.ErrFixtureUserExists},
		"created username":    {request("control-user", "p", "p"), app.ErrFixtureUserExists},
		"primary project":     {request("u", "p", "project"), app.ErrFixtureProjectExists},
		"configured project":  {request("u", "p", "second-project"), app.ErrFixtureProjectExists},
		"created project":     {request("u", "p", "control-project"), app.ErrFixtureProjectExists},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			service, _, _ := newFixtureControlService(t, idSequence("a", "b", "c", "d"))
			_, err := service.CreateFixture(controlRequest)
			require.NoError(t, err)
			before := service.ListFixtures()

			_, err = service.CreateFixture(test.request)

			assert.ErrorIs(t, err, test.err)
			assert.Equal(t, before, service.ListFixtures())
		})
	}
}

func TestCreateFixtureRequiresDistinctGeneratedIDs(t *testing.T) {
	tests := map[string]func() string{
		"no generator":          nil,
		"empty ID":              idSequence("control-user-id"),
		"same user and project": idSequence("same-id", "same-id"),
		"existing user ID":      idSequence("second-user-id", "control-project-id"),
		"existing project ID":   idSequence("control-user-id", "project-id"),
	}
	for name, ids := range tests {
		t.Run(name, func(t *testing.T) {
			service, _, _ := newFixtureControlService(t, ids)
			before := service.ListFixtures()

			_, err := service.CreateFixture(controlRequest)

			assert.ErrorIs(t, err, app.ErrFixtureGeneration)
			assert.Equal(t, before, service.ListFixtures())
		})
	}
}

func TestListFixturesMarksConfiguredFixtures(t *testing.T) {
	service, primary, second := newFixtureControlService(t, idSequence("control-user-id", "control-project-id"))
	created, err := service.CreateFixture(controlRequest)
	require.NoError(t, err)

	entries := service.ListFixtures()

	assert.Equal(t, []app.FixtureEntry{
		{Fixture: primary, Configured: true},
		{Fixture: second, Configured: true},
		{Fixture: created, Configured: false},
	}, entries)
}

func TestRemoveFixtureInvalidatesItsTokensAndCredentials(t *testing.T) {
	service, primary, _ := newFixtureControlService(t, idSequence("control-user-id", "control-project-id"))
	created, err := service.CreateFixture(controlRequest)
	require.NoError(t, err)
	token, err := service.Authenticate(controlCredentials(created))
	require.NoError(t, err)
	credential, secret, err := service.CreateApplicationCredential(
		token.ID, created.User.ID, domain.ApplicationCredentialRequest{Name: "ci"},
	)
	require.NoError(t, err)
	primaryToken, err := service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: primary.User.ID}, Project: domain.Selector{ID: primary.Project.ID}, Password: "password",
	})
	require.NoError(t, err)

	err = service.RemoveFixture(created.User.ID)

	require.NoError(t, err)
	assert.ErrorIs(t, service.Validate(token.ID), app.ErrInvalidToken)
	_, err = service.Authenticate(controlCredentials(created))
	assert.ErrorIs(t, err, app.ErrInvalidCredentials)
	_, err = service.AuthenticateApplicationCredential(domain.ApplicationCredentialAuth{
		ID: credential.ID, Secret: secret,
	})
	assert.ErrorIs(t, err, app.ErrApplicationCredentialNotFound)
	assert.False(t, service.HasProject(created.Project.ID))
	assert.NoError(t, service.Validate(primaryToken.ID))
	assert.Len(t, service.ListFixtures(), 2)
}

func TestRemoveFixtureRefusesConfiguredAndUnknownFixtures(t *testing.T) {
	service, primary, second := newFixtureControlService(t, idSequence())
	tests := map[string]struct {
		userID string
		err    error
	}{
		"primary":    {primary.User.ID, app.ErrFixtureConfigured},
		"configured": {second.User.ID, app.ErrFixtureConfigured},
		"unknown":    {"unknown-user-id", app.ErrFixtureNotFound},
		"project ID": {second.Project.ID, app.ErrFixtureNotFound},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			err := service.RemoveFixture(test.userID)

			assert.ErrorIs(t, err, test.err)
			assert.Len(t, service.ListFixtures(), 2)
		})
	}
}

func TestRemovedFixtureNamesCanBeReused(t *testing.T) {
	service, _, _ := newFixtureControlService(t, idSequence("first-user", "first-project", "next-user", "next-project"))
	first, err := service.CreateFixture(controlRequest)
	require.NoError(t, err)
	require.NoError(t, service.RemoveFixture(first.User.ID))

	next, err := service.CreateFixture(controlRequest)

	require.NoError(t, err)
	assert.Equal(t, "next-user", next.User.ID)
	assert.Equal(t, "next-project", next.Project.ID)
	_, err = service.Authenticate(controlCredentials(next))
	assert.NoError(t, err)
}

func TestResetRemovesCreatedFixturesAndKeepsConfiguredOnes(t *testing.T) {
	primary, credentials := testIdentity()
	service := app.New(primary, credentials.Password, time.Hour, time.Now,
		func() string { return "entropy" }, store.New(), store.NewApplicationCredentials(),
		bytes.NewReader(sequentialBytes(64)),
	).WithFixtureIDs(idSequence("control-user-id", "control-project-id", "again-user-id", "again-project-id"))
	created, err := service.CreateFixture(controlRequest)
	require.NoError(t, err)
	token, err := service.Authenticate(controlCredentials(created))
	require.NoError(t, err)

	service.Reset()

	assert.Equal(t, []app.FixtureEntry{{Fixture: primary, Configured: true}}, service.ListFixtures())
	assert.ErrorIs(t, service.Validate(token.ID), app.ErrInvalidToken)
	assert.False(t, service.HasProject(created.Project.ID))
	_, err = service.Authenticate(credentials)
	assert.NoError(t, err)
	_, err = service.CreateFixture(controlRequest)
	assert.NoError(t, err)
}
