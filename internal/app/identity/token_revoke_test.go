package identity_test

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/auth.py#L338-L357
func TestRevokeTokenRemovesOnlyTheOwnedSubjectAndAllowsSelfRevocation(t *testing.T) {
	f := newCredentialFixture(t, nil)
	_, credentials := testIdentity()
	subject, err := f.service.Authenticate(credentials)
	require.NoError(t, err)
	unrelated, err := f.service.Authenticate(credentials)
	require.NoError(t, err)

	require.NoError(t, f.service.RevokeToken(f.password.ID, subject.ID, false))

	assert.ErrorIs(t, f.service.Validate(subject.ID), app.ErrInvalidToken)
	assert.NoError(t, f.service.Validate(f.password.ID))
	assert.NoError(t, f.service.Validate(unrelated.ID))
	_, removedErr := f.service.GetToken(f.password.ID, subject.ID, true)
	assert.ErrorIs(t, removedErr, app.ErrSubjectTokenNotFound)
	assert.ErrorIs(t, f.service.RevokeToken(f.password.ID, subject.ID, true), app.ErrSubjectTokenNotFound)

	require.NoError(t, f.service.RevokeToken(f.password.ID, f.password.ID, false))

	assert.ErrorIs(t, f.service.Validate(f.password.ID), app.ErrInvalidToken)
	assert.NoError(t, f.service.Validate(unrelated.ID))
}

func TestRevokeTokenChecksAuthenticationAndSubjectBeforeOwnerPolicy(t *testing.T) {
	service, _, credentials, second := newMultiFixtureService(t)
	caller, err := service.Authenticate(credentials)
	require.NoError(t, err)
	foreign, err := service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: second.User.ID}, Project: domain.Selector{ID: second.Project.ID},
		Password: secondPassword,
	})
	require.NoError(t, err)

	foreignErr := service.RevokeToken(caller.ID, foreign.ID, false)
	emptyErr := service.RevokeToken(caller.ID, "", false)
	missingErr := service.RevokeToken(caller.ID, "missing-subject", false)

	assert.ErrorIs(t, foreignErr, app.ErrForbidden)
	assert.ErrorIs(t, emptyErr, app.ErrEmptySubjectToken)
	assert.ErrorIs(t, missingErr, app.ErrSubjectTokenNotFound)
	assert.NoError(t, service.Validate(caller.ID))
	assert.NoError(t, service.Validate(foreign.ID))
	service.InvalidateToken(caller.ID)
	for _, subject := range []string{foreign.ID, "", "missing-subject"} {
		assert.ErrorIs(t, service.RevokeToken(caller.ID, subject, true), app.ErrInvalidToken)
	}
	assert.NoError(t, service.Validate(foreign.ID))
}

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/token/provider.py#L406-L410
func TestRevokeTokenUsesGraceForPolicyButRequiresLiveSubjectForRemoval(t *testing.T) {
	_, primary, credentials, second := newMultiFixtureService(t)
	now := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	service := app.New(primary, credentials.Password, time.Hour,
		func() time.Time { return now }, func() string { return "entropy" },
		store.New(), store.NewApplicationCredentials(), nil,
	).WithFixture(second, secondPassword)
	own, err := service.Authenticate(credentials)
	require.NoError(t, err)
	foreign, err := service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: second.User.ID}, Project: domain.Selector{ID: second.Project.ID},
		Password: secondPassword,
	})
	require.NoError(t, err)
	now = own.ExpiresAt
	caller, err := service.Authenticate(credentials)
	require.NoError(t, err)

	assert.ErrorIs(t, service.RevokeToken(caller.ID, own.ID, false), app.ErrSubjectTokenNotFound)
	assert.ErrorIs(t, service.RevokeToken(caller.ID, own.ID, true), app.ErrSubjectTokenNotFound)
	assert.ErrorIs(t, service.RevokeToken(caller.ID, foreign.ID, false), app.ErrSubjectTokenNotFound)
	assert.ErrorIs(t, service.RevokeToken(caller.ID, foreign.ID, true), app.ErrForbidden)
	assert.ErrorIs(t, service.RevokeToken(own.ID, caller.ID, true), app.ErrInvalidToken)
	preserved, graceErr := service.GetToken(caller.ID, own.ID, true)
	require.NoError(t, graceErr)
	assert.Equal(t, own, preserved)
}

func TestRestrictedApplicationCredentialCanRevokeOwnedTokensWithoutDeletingCredential(t *testing.T) {
	f := newCredentialFixture(t, sequentialBytes(96))
	credential, secret, err := f.service.CreateApplicationCredential(f.password.ID, f.fixture.User.ID,
		domain.ApplicationCredentialRequest{Name: "token-revoker"})
	require.NoError(t, err)
	auth := domain.ApplicationCredentialAuth{ID: credential.ID, Secret: secret}
	caller, err := f.service.AuthenticateApplicationCredential(auth)
	require.NoError(t, err)
	subject, err := f.service.AuthenticateApplicationCredential(auth)
	require.NoError(t, err)

	require.NoError(t, f.service.RevokeToken(caller.ID, subject.ID, false))
	require.NoError(t, f.service.RevokeToken(caller.ID, f.password.ID, false))

	assert.ErrorIs(t, f.service.Validate(subject.ID), app.ErrInvalidToken)
	assert.ErrorIs(t, f.service.Validate(f.password.ID), app.ErrInvalidToken)
	assert.NoError(t, f.service.Validate(caller.ID))
	stored, credentialErr := f.service.GetApplicationCredential(caller.ID, f.fixture.User.ID, credential.ID)
	require.NoError(t, credentialErr)
	assert.Equal(t, credential, stored)
	fresh, freshErr := f.service.AuthenticateApplicationCredential(auth)
	require.NoError(t, freshErr)
	assert.NoError(t, f.service.Validate(fresh.ID))
}

func TestConcurrentTokenRevocationsRemoveTheSubjectOnce(t *testing.T) {
	f := newCredentialFixture(t, nil)
	_, credentials := testIdentity()
	subject, err := f.service.Authenticate(credentials)
	require.NoError(t, err)
	const attempts = 16
	results := make(chan error, attempts)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for range attempts {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			results <- f.service.RevokeToken(f.password.ID, subject.ID, false)
		}()
	}

	close(start)
	workers.Wait()
	close(results)
	succeeded := 0
	for result := range results {
		if result == nil {
			succeeded++
			continue
		}
		assert.ErrorIs(t, result, app.ErrSubjectTokenNotFound)
	}

	assert.Equal(t, 1, succeeded)
	assert.NoError(t, f.service.Validate(f.password.ID))
	assert.ErrorIs(t, f.service.Validate(subject.ID), app.ErrInvalidToken)
}
