package identity_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func TestListTokenProjectsReturnsOnlyTheUsersProject(t *testing.T) {
	service, primary, credentials, second := newMultiFixtureService(t)
	primaryToken, err := service.Authenticate(credentials)
	require.NoError(t, err)
	secondToken, err := service.Authenticate(domain.Credentials{
		User:     domain.Selector{ID: second.User.ID},
		Scope:    projectScope(domain.Selector{ID: second.Project.ID}),
		Password: secondPassword,
	})
	require.NoError(t, err)

	primaryProjects, primaryErr := service.ListTokenProjects(primaryToken.ID)
	secondProjects, secondErr := service.ListTokenProjects(secondToken.ID)

	require.NoError(t, primaryErr)
	require.NoError(t, secondErr)
	assert.Equal(t, []string{primary.Project.ID}, projectIDs(primaryProjects))
	assert.Equal(t, []string{second.Project.ID}, projectIDs(secondProjects))
}

func TestListTokenProjectsRequiresLiveToken(t *testing.T) {
	service, _, credentials, _ := newMultiFixtureService(t)
	token, err := service.Authenticate(credentials)
	require.NoError(t, err)
	service.InvalidateToken(token.ID)

	projects, err := service.ListTokenProjects(token.ID)

	assert.ErrorIs(t, err, app.ErrInvalidToken)
	assert.Nil(t, projects)
}

func TestListUserProjectsAllowsOnlyTheTokenUser(t *testing.T) {
	service, primary, credentials, second := newMultiFixtureService(t)
	token, err := service.Authenticate(credentials)
	require.NoError(t, err)

	own, _, ownErr := service.ListUserProjects(token.ID, primary.User.ID, app.ListFilters{}, "")
	other, _, otherErr := service.ListUserProjects(token.ID, second.User.ID, app.ListFilters{}, "")
	unknown, _, unknownErr := service.ListUserProjects(token.ID, "unknown-user", app.ListFilters{}, "")

	require.NoError(t, ownErr)
	assert.Equal(t, []string{primary.Project.ID}, projectIDs(own))
	assert.ErrorIs(t, otherErr, app.ErrForbidden)
	assert.Nil(t, other)
	assert.ErrorIs(t, unknownErr, app.ErrForbidden)
	assert.Nil(t, unknown)
}

func TestListUserProjectsFilters(t *testing.T) {
	service, primary, credentials, _ := newMultiFixtureService(t)
	token, err := service.Authenticate(credentials)
	require.NoError(t, err)
	tests := map[string]struct {
		query  map[string][]string
		listed bool
	}{
		"matching name":      {query: map[string][]string{"name": {primary.Project.Name}}, listed: true},
		"other name":         {query: map[string][]string{"name": {"other"}}},
		"repeated names":     {query: map[string][]string{"name": {primary.Project.Name, "other"}}},
		"matching domain":    {query: map[string][]string{"domain_id": {primary.Project.Domain.ID}}, listed: true},
		"other domain":       {query: map[string][]string{"domain_id": {"other"}}},
		"enabled true":       {query: map[string][]string{"enabled": {"true"}}, listed: true},
		"enabled unknown":    {query: map[string][]string{"enabled": {"maybe"}}, listed: true},
		"enabled empty":      {query: map[string][]string{"enabled": {""}}, listed: true},
		"enabled false":      {query: map[string][]string{"enabled": {"false"}}},
		"enabled zero":       {query: map[string][]string{"enabled": {"0"}}},
		"enabled padded off": {query: map[string][]string{"enabled": {" OFF "}}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			projects, _, err := service.ListUserProjects(token.ID, primary.User.ID,
				app.NewListFilters(test.query, app.UserProjectListFilters...), "")

			require.NoError(t, err)
			if test.listed {
				assert.Equal(t, []string{primary.Project.ID}, projectIDs(projects))
			} else {
				assert.Empty(t, projects)
			}
		})
	}
}

func TestGetProjectAllowsOnlyTheTokenProject(t *testing.T) {
	service, primary, credentials, second := newMultiFixtureService(t)
	token, err := service.Authenticate(credentials)
	require.NoError(t, err)

	own, ownErr := service.GetProject(token.ID, primary.Project.ID)
	other, otherErr := service.GetProject(token.ID, second.Project.ID)
	unknown, unknownErr := service.GetProject(token.ID, "unknown-project")

	require.NoError(t, ownErr)
	assert.Equal(t, primary.Project.ID, own.ID)
	assert.ErrorIs(t, otherErr, app.ErrForbidden)
	assert.Zero(t, other)
	assert.ErrorIs(t, unknownErr, app.ErrForbidden)
	assert.Zero(t, unknown)
}

func TestListTokenDomainsIsEmptyForProjectRoles(t *testing.T) {
	service, _, credentials, _ := newMultiFixtureService(t)
	token, err := service.Authenticate(credentials)
	require.NoError(t, err)

	domains, err := service.ListTokenDomains(token.ID)

	require.NoError(t, err)
	assert.Empty(t, domains)
	assert.NotNil(t, domains)
}

func TestGetDomainAllowsOnlyTheTokenProjectDomain(t *testing.T) {
	service, primary, credentials, _ := newMultiFixtureService(t)
	token, err := service.Authenticate(credentials)
	require.NoError(t, err)

	own, ownErr := service.GetDomain(token.ID, primary.Project.Domain.ID)
	userDomain, userDomainErr := service.GetDomain(token.ID, primary.User.Domain.ID)
	unknown, unknownErr := service.GetDomain(token.ID, "unknown-domain")

	require.NoError(t, ownErr)
	assert.Equal(t, primary.Project.Domain.ID, own.ID)
	assert.ErrorIs(t, userDomainErr, app.ErrForbidden)
	assert.Zero(t, userDomain)
	assert.ErrorIs(t, unknownErr, app.ErrForbidden)
	assert.Zero(t, unknown)
}

func TestProjectAndDomainReadsRequireLiveToken(t *testing.T) {
	service, primary, credentials, _ := newMultiFixtureService(t)
	token, err := service.Authenticate(credentials)
	require.NoError(t, err)
	service.InvalidateToken(token.ID)

	_, projectErr := service.GetProject(token.ID, primary.Project.ID)
	domains, domainsErr := service.ListTokenDomains(token.ID)
	_, domainErr := service.GetDomain(token.ID, primary.Project.Domain.ID)

	assert.ErrorIs(t, projectErr, app.ErrInvalidToken)
	assert.ErrorIs(t, domainsErr, app.ErrInvalidToken)
	assert.Nil(t, domains)
	assert.ErrorIs(t, domainErr, app.ErrInvalidToken)
}
