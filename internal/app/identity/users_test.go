package identity_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/policies/user.py#L80-L88
func TestGetUserAllowsOnlyTheTokenOwner(t *testing.T) {
	service, primary, credentials, second := newMultiFixtureService(t)
	primaryToken, err := service.Authenticate(credentials)
	require.NoError(t, err)
	secondToken, err := service.Authenticate(domain.Credentials{
		User:     domain.Selector{ID: second.User.ID},
		Scope:    projectScope(domain.Selector{ID: second.Project.ID}),
		Password: secondPassword,
	})
	require.NoError(t, err)

	for _, principal := range []struct {
		name    string
		token   string
		own     domain.User
		foreign domain.User
	}{
		{name: "primary fixture", token: primaryToken.ID, own: primary.User, foreign: second.User},
		{name: "additional fixture", token: secondToken.ID, own: second.User, foreign: primary.User},
	} {
		t.Run(principal.name, func(t *testing.T) {
			own, ownErr := service.GetUser(principal.token, principal.own.ID)
			foreign, foreignErr := service.GetUser(principal.token, principal.foreign.ID)
			missing, missingErr := service.GetUser(principal.token, "missing-user")

			require.NoError(t, ownErr)
			assert.Equal(t, principal.own.ID, own.ID)
			assert.Equal(t, principal.own.Name, own.Name)
			assert.Equal(t, principal.own.Domain.ID, own.DomainID)
			assert.ErrorIs(t, foreignErr, app.ErrForbidden)
			assert.Zero(t, foreign)
			assert.ErrorIs(t, missingErr, app.ErrForbidden)
			assert.Zero(t, missing)
		})
	}
}

func TestGetUserChecksTokenBeforeUserAccess(t *testing.T) {
	f := newCredentialFixture(t, nil)
	f.service.InvalidateToken(f.password.ID)

	for _, token := range []string{"", "unknown-token", f.password.ID} {
		for _, userID := range []string{f.fixture.User.ID, "other-user"} {
			user, err := f.service.GetUser(token, userID)

			assert.ErrorIs(t, err, app.ErrInvalidToken)
			assert.Zero(t, user)
		}
	}
}

func TestGetUserHonorsTokenExpiry(t *testing.T) {
	f := newCredentialFixture(t, nil)
	*f.now = f.password.ExpiresAt.Add(-time.Nanosecond)

	user, liveErr := f.service.GetUser(f.password.ID, f.fixture.User.ID)

	require.NoError(t, liveErr)
	assert.Equal(t, f.fixture.User.ID, user.ID)
	*f.now = f.password.ExpiresAt
	expired, expiredErr := f.service.GetUser(f.password.ID, f.fixture.User.ID)

	assert.ErrorIs(t, expiredErr, app.ErrInvalidToken)
	assert.Zero(t, expired)
}

func TestGetUserAcceptsLiveApplicationCredentialOwner(t *testing.T) {
	f := newCredentialFixture(t, sequentialBytes(96))
	credential, secret, err := f.service.CreateApplicationCredential(
		f.password.ID, f.fixture.User.ID, domain.ApplicationCredentialRequest{Name: "user-reader"},
	)
	require.NoError(t, err)
	token, err := f.service.AuthenticateApplicationCredential(domain.ApplicationCredentialAuth{
		ID: credential.ID, Secret: secret,
	})
	require.NoError(t, err)

	user, ownErr := f.service.GetUser(token.ID, f.fixture.User.ID)
	other, otherErr := f.service.GetUser(token.ID, "other-user")

	require.NoError(t, ownErr)
	assert.Equal(t, f.fixture.User.ID, user.ID)
	assert.ErrorIs(t, otherErr, app.ErrForbidden)
	assert.Zero(t, other)
	require.NoError(t, f.service.DeleteApplicationCredential(f.password.ID, f.fixture.User.ID, credential.ID))
	revoked, revokedErr := f.service.GetUser(token.ID, f.fixture.User.ID)

	assert.ErrorIs(t, revokedErr, app.ErrInvalidToken)
	assert.Zero(t, revoked)
}
