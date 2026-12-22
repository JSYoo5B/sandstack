package identity_test

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func TestUnscopedPasswordAuthenticationCanDiscoverAndExchangeForItsProject(t *testing.T) {
	service, primary, credentials, _ := newMultiFixtureService(t)
	credentials.Scope.Project = domain.Selector{}

	unscoped, err := service.Authenticate(credentials)

	require.NoError(t, err)
	assert.True(t, unscoped.Unscoped())
	assert.Equal(t, primary.User, tokenFixture(unscoped).User)
	assert.Zero(t, tokenFixture(unscoped).Project)
	assert.Zero(t, tokenFixture(unscoped).Role)
	assert.NoError(t, service.Validate(unscoped.ID))
	userID, userErr := service.UserForToken(unscoped.ID)
	require.NoError(t, userErr)
	assert.Equal(t, primary.User.ID, userID)
	_, projectErr := service.ProjectForToken(unscoped.ID)
	assert.ErrorIs(t, projectErr, app.ErrProjectScopeRequired)
	projects, projectsErr := service.ListTokenProjects(unscoped.ID)
	require.NoError(t, projectsErr)
	require.Equal(t, []string{primary.Project.ID}, projectIDs(projects))

	scoped, scopeErr := service.AuthenticateToken(domain.TokenAuth{
		ID: unscoped.ID, Scope: projectScope(domain.Selector{ID: projects[0].ID}),
	})

	require.NoError(t, scopeErr)
	assert.False(t, scoped.Unscoped())
	assert.Equal(t, primary, tokenFixture(scoped))
	assert.Equal(t, unscoped.ExpiresAt, scoped.ExpiresAt)
	assert.Equal(t, unscoped.AuditID, scoped.AuditChainID)
	projectID, projectErr := service.ProjectForToken(scoped.ID)
	require.NoError(t, projectErr)
	assert.Equal(t, primary.Project.ID, projectID)
	read, readErr := getToken(service, unscoped.ID, scoped.ID, false)
	require.NoError(t, readErr)
	assert.Equal(t, scoped, read)
}

func TestUnscopedSessionsKeepOwnerReadsAndDenyProjectRoleReads(t *testing.T) {
	service, primary, credentials, second := newMultiFixtureService(t)
	credentials.Scope.Project = domain.Selector{}
	token, err := service.Authenticate(credentials)
	require.NoError(t, err)

	user, userErr := service.GetUser(token.ID, primary.User.ID)
	self, selfErr := getToken(service, token.ID, token.ID, false)
	projects, _, projectsErr := service.ListUserProjects(token.ID, primary.User.ID, app.ListFilters{}, "")
	domains, domainsErr := service.ListTokenDomains(token.ID)
	_, foreignErr := service.GetUser(token.ID, second.User.ID)
	_, projectErr := service.GetProject(token.ID, primary.Project.ID)
	_, domainErr := service.GetDomain(token.ID, primary.Project.Domain.ID)

	require.NoError(t, userErr)
	assert.Equal(t, primary.User.ID, user.ID)
	require.NoError(t, selfErr)
	assert.Equal(t, token, self)
	require.NoError(t, projectsErr)
	assert.Equal(t, []string{primary.Project.ID}, projectIDs(projects))
	require.NoError(t, domainsErr)
	assert.Empty(t, domains)
	assert.NotNil(t, domains)
	assert.ErrorIs(t, foreignErr, app.ErrForbidden)
	assert.ErrorIs(t, projectErr, app.ErrForbidden)
	assert.ErrorIs(t, domainErr, app.ErrForbidden)

	require.NoError(t, revokeToken(service, token.ID, token.ID, false, true))
	assert.ErrorIs(t, service.Validate(token.ID), app.ErrInvalidToken)
	_, invalidProjectErr := service.ProjectForToken(token.ID)
	assert.ErrorIs(t, invalidProjectErr, app.ErrInvalidToken)
}

func TestTokenAuthenticationCanReturnToUnscopedWithoutLosingRootAuditLineage(t *testing.T) {
	f := newCredentialFixture(t, nil)

	unscoped, err := f.service.AuthenticateToken(domain.TokenAuth{ID: f.password.ID})
	require.NoError(t, err)
	scoped, scopeErr := f.service.AuthenticateToken(domain.TokenAuth{
		ID: unscoped.ID, Scope: projectScope(domain.Selector{ID: f.fixture.Project.ID}),
	})
	require.NoError(t, scopeErr)
	assert.True(t, unscoped.Unscoped())
	assert.Zero(t, tokenFixture(unscoped).Project)
	assert.Zero(t, tokenFixture(unscoped).Role)
	assert.Equal(t, f.fixture.User, tokenFixture(unscoped).User)
	assert.False(t, scoped.Unscoped())
	assert.Equal(t, f.fixture, tokenFixture(scoped))
	assert.Equal(t, f.password.ExpiresAt, unscoped.ExpiresAt)
	assert.Equal(t, f.password.ExpiresAt, scoped.ExpiresAt)
	assert.Equal(t, f.password.AuditID, unscoped.AuditChainID)
	assert.Equal(t, f.password.AuditID, scoped.AuditChainID)
	read, readErr := getToken(f.service, scoped.ID, unscoped.ID, false)
	require.NoError(t, readErr)
	assert.Equal(t, unscoped, read)

	require.NoError(t, revokeToken(f.service, f.password.ID, f.password.ID, false, true))
	assert.ErrorIs(t, f.service.Validate(unscoped.ID), app.ErrInvalidToken)
	assert.ErrorIs(t, f.service.Validate(scoped.ID), app.ErrInvalidToken)
}

func TestEachUnscopedFixtureCanDiscoverOnlyItsOwnProject(t *testing.T) {
	service, primary, credentials, second := newMultiFixtureService(t)
	credentials.Scope.Project = domain.Selector{}
	primaryToken, err := service.Authenticate(credentials)
	require.NoError(t, err)
	secondToken, err := service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: second.User.ID}, Password: secondPassword,
	})
	require.NoError(t, err)

	primaryProjects, primaryErr := service.ListTokenProjects(primaryToken.ID)
	secondProjects, secondErr := service.ListTokenProjects(secondToken.ID)
	_, foreignScopeErr := service.AuthenticateToken(domain.TokenAuth{
		ID: primaryToken.ID, Scope: projectScope(domain.Selector{ID: second.Project.ID}),
	})
	_, foreignTokenErr := getToken(service, primaryToken.ID, secondToken.ID, false)
	require.NoError(t, primaryErr)
	require.NoError(t, secondErr)
	assert.Equal(t, []string{primary.Project.ID}, projectIDs(primaryProjects))
	assert.Equal(t, []string{second.Project.ID}, projectIDs(secondProjects))
	assert.ErrorIs(t, foreignScopeErr, app.ErrNoProjectAccess)
	assert.ErrorIs(t, foreignTokenErr, app.ErrForbidden)
}

func TestExpiredUnscopedTokensRetainScopeStateOnlyForGraceIntrospection(t *testing.T) {
	f := newCredentialFixture(t, nil)
	_, credentials := testIdentity()
	credentials.Scope.Project = domain.Selector{}
	subject, err := f.service.Authenticate(credentials)
	require.NoError(t, err)
	*f.now = subject.ExpiresAt
	caller, err := f.service.Authenticate(credentials)
	require.NoError(t, err)

	assert.ErrorIs(t, f.service.Validate(subject.ID), app.ErrInvalidToken)
	_, expiredErr := getToken(f.service, caller.ID, subject.ID, false)
	assert.ErrorIs(t, expiredErr, app.ErrSubjectTokenNotFound)
	retained, retainedErr := getToken(f.service, caller.ID, subject.ID, true)
	require.NoError(t, retainedErr)
	assert.Equal(t, subject, retained)
	assert.True(t, retained.Unscoped())
	assert.Zero(t, tokenFixture(retained).Project)
	assert.Zero(t, tokenFixture(retained).Role)
	_, proofErr := f.service.AuthenticateToken(domain.TokenAuth{ID: subject.ID})
	assert.ErrorIs(t, proofErr, app.ErrSubjectTokenNotFound)
	assert.ErrorIs(t, revokeToken(f.service, caller.ID, subject.ID, true, true), app.ErrSubjectTokenNotFound)
}

func TestUnscopedApplicationCredentialsStayRolelessAndCannotEscalate(t *testing.T) {
	for _, unrestricted := range []bool{false, true} {
		name := "restricted"
		if unrestricted {
			name = "unrestricted"
		}
		t.Run(name, func(t *testing.T) {
			f := newCredentialFixture(t, sequentialBytes(256))
			_, credentials := testIdentity()
			credentials.Scope.Project = domain.Selector{}
			owner, err := f.service.Authenticate(credentials)
			require.NoError(t, err)
			credential, secret, err := f.service.CreateApplicationCredential(owner.ID, f.fixture.User.ID,
				domain.ApplicationCredentialRequest{Name: "unscoped", Unrestricted: &unrestricted})
			require.NoError(t, err)
			assert.Empty(t, credential.ProjectID)
			assert.Equal(t, []domain.Role{}, credential.Roles)
			token, err := f.service.AuthenticateApplicationCredential(domain.ApplicationCredentialAuth{
				ID: credential.ID, Secret: secret,
			})
			require.NoError(t, err)

			assert.True(t, token.Unscoped())
			assert.Zero(t, tokenFixture(token).Project)
			assert.Zero(t, tokenFixture(token).Role)
			assert.NoError(t, f.service.Validate(token.ID))
			_, projectErr := f.service.ProjectForToken(token.ID)
			assert.ErrorIs(t, projectErr, app.ErrProjectScopeRequired)
			listed, listErr := f.service.ListApplicationCredentials(token.ID, f.fixture.User.ID, "")
			require.NoError(t, listErr)
			assert.Equal(t, []domain.ApplicationCredential{credential}, listed)
			_, ownReadErr := f.service.GetApplicationCredential(token.ID, f.fixture.User.ID, credential.ID)
			assert.NoError(t, ownReadErr)
			read, readErr := getToken(f.service, owner.ID, token.ID, false)
			require.NoError(t, readErr)
			assert.Equal(t, token, read)
			for _, scope := range []domain.Selector{{}, {ID: f.fixture.Project.ID}} {
				_, delegatedErr := f.service.AuthenticateToken(domain.TokenAuth{ID: token.ID, Scope: projectScope(scope)})
				assert.ErrorIs(t, delegatedErr, app.ErrDelegatedToken)
			}
			_, _, createErr := f.service.CreateApplicationCredential(token.ID, f.fixture.User.ID,
				domain.ApplicationCredentialRequest{Name: "child"})
			if unrestricted {
				assert.NoError(t, createErr)
			} else {
				assert.ErrorIs(t, createErr, app.ErrForbidden)
			}

			require.NoError(t, f.service.DeleteApplicationCredential(owner.ID, f.fixture.User.ID, credential.ID))
			assert.ErrorIs(t, f.service.Validate(token.ID), app.ErrInvalidToken)
			assert.NoError(t, f.service.Validate(owner.ID))
		})
	}
}

func TestUnscopedApplicationCredentialRoleRequestsCannotUseMembershipRoles(t *testing.T) {
	f := newCredentialFixture(t, sequentialBytes(96))
	_, credentials := testIdentity()
	credentials.Scope.Project = domain.Selector{}
	owner, err := f.service.Authenticate(credentials)
	require.NoError(t, err)

	for _, test := range []struct {
		name string
		role domain.Selector
		want error
	}{
		{name: "known role ID", role: domain.Selector{ID: f.fixture.Role.ID}, want: app.ErrInvalidApplicationCredential},
		{name: "known role name", role: domain.Selector{Name: f.fixture.Role.Name}, want: app.ErrInvalidApplicationCredential},
		{name: "unknown role ID", role: domain.Selector{ID: "unknown-role"}, want: app.ErrInvalidApplicationCredential},
		{name: "unknown role name", role: domain.Selector{Name: "unknown-role"}, want: app.ErrRoleNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, _, roleErr := f.service.CreateApplicationCredential(owner.ID, f.fixture.User.ID,
				domain.ApplicationCredentialRequest{Name: test.name, Roles: []domain.Selector{test.role}})

			assert.ErrorIs(t, roleErr, test.want)
		})
	}
	listed, listErr := f.service.ListApplicationCredentials(owner.ID, f.fixture.User.ID, "")
	require.NoError(t, listErr)
	assert.Empty(t, listed)
	assert.NoError(t, f.service.Validate(owner.ID))
}

func TestUnscopedCredentialAuthenticationDoesNotExposeStoredCredentialData(t *testing.T) {
	f := newCredentialFixture(t, sequentialBytes(96))
	_, credentials := testIdentity()
	credentials.Scope.Project = domain.Selector{}
	owner, err := f.service.Authenticate(credentials)
	require.NoError(t, err)
	description := "unscoped credential"
	expiresAt := f.now.Add(2 * time.Hour)
	originalExpiry := expiresAt
	unrestricted := false
	credential, secret, err := f.service.CreateApplicationCredential(owner.ID, f.fixture.User.ID,
		domain.ApplicationCredentialRequest{
			Name: "isolated", Description: &description, ExpiresAt: &expiresAt, Unrestricted: &unrestricted,
		})
	require.NoError(t, err)
	originalSalt := slices.Clone(credential.SecretSalt)
	originalHash := slices.Clone(credential.SecretHash)
	auth := domain.ApplicationCredentialAuth{ID: credential.ID, Secret: secret}
	token, err := f.service.AuthenticateApplicationCredential(auth)
	require.NoError(t, err)
	require.NotNil(t, token.ApplicationCredential)

	token.ApplicationCredential.SecretSalt[0] ^= 0xff
	token.ApplicationCredential.SecretHash[0] ^= 0xff
	*token.ApplicationCredential.Description = "changed"
	*token.ApplicationCredential.ExpiresAt = time.Time{}
	*token.ApplicationCredential.Unrestricted = true
	stored, err := f.service.GetApplicationCredential(owner.ID, f.fixture.User.ID, credential.ID)

	require.NoError(t, err)
	assert.Equal(t, originalSalt, stored.SecretSalt)
	assert.Equal(t, originalHash, stored.SecretHash)
	assert.Equal(t, "unscoped credential", *stored.Description)
	assert.Equal(t, originalExpiry, *stored.ExpiresAt)
	assert.False(t, *stored.Unrestricted)
	_, authErr := f.service.AuthenticateApplicationCredential(auth)
	assert.NoError(t, authErr)
}
