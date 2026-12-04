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

	require.NoError(t, revokeToken(f.service, f.password.ID, subject.ID, false, true))

	assert.ErrorIs(t, f.service.Validate(subject.ID), app.ErrInvalidToken)
	assert.NoError(t, f.service.Validate(f.password.ID))
	assert.NoError(t, f.service.Validate(unrelated.ID))
	_, removedErr := getToken(f.service, f.password.ID, subject.ID, true)
	assert.ErrorIs(t, removedErr, app.ErrSubjectTokenNotFound)
	assert.ErrorIs(t, revokeToken(f.service, f.password.ID, subject.ID, true, true), app.ErrSubjectTokenNotFound)

	require.NoError(t, revokeToken(f.service, f.password.ID, f.password.ID, false, true))

	assert.ErrorIs(t, f.service.Validate(f.password.ID), app.ErrInvalidToken)
	assert.NoError(t, f.service.Validate(unrelated.ID))
}

func TestRevokeTokenChecksAuthenticationAndSubjectBeforeOwnerPolicy(t *testing.T) {
	service, _, credentials, second := newMultiFixtureService(t)
	caller, err := service.Authenticate(credentials)
	require.NoError(t, err)
	foreign, err := service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: second.User.ID}, Scope: projectScope(domain.Selector{ID: second.Project.ID}),
		Password: secondPassword,
	})
	require.NoError(t, err)

	foreignErr := revokeToken(service, caller.ID, foreign.ID, false, true)
	emptyErr := revokeToken(service, caller.ID, "", false, true)
	missingErr := revokeToken(service, caller.ID, "missing-subject", false, true)

	assert.ErrorIs(t, foreignErr, app.ErrForbidden)
	assert.ErrorIs(t, emptyErr, app.ErrEmptySubjectToken)
	assert.ErrorIs(t, missingErr, app.ErrSubjectTokenNotFound)
	assert.NoError(t, service.Validate(caller.ID))
	assert.NoError(t, service.Validate(foreign.ID))
	service.InvalidateToken(caller.ID)
	for _, subject := range []string{foreign.ID, "", "missing-subject"} {
		assert.ErrorIs(t, revokeToken(service, caller.ID, subject, true, true), app.ErrInvalidToken)
	}
	assert.NoError(t, service.Validate(foreign.ID))
}

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/token/provider.py#L406-L410
func TestRevokeTokenUsesGraceForPolicyButRequiresLiveSubjectForRemoval(t *testing.T) {
	primary, credentials := testIdentity()
	now := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	service := newService(primary, credentials.Password, time.Hour,
		func() time.Time { return now }, func() string { return "entropy" },
		store.New(), store.NewApplicationCredentials(), nil,
	)
	second := createSecondFixture(t, service)
	own, err := service.Authenticate(credentials)
	require.NoError(t, err)
	foreign, err := service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: second.User.ID}, Scope: projectScope(domain.Selector{ID: second.Project.ID}),
		Password: secondPassword,
	})
	require.NoError(t, err)
	now = own.ExpiresAt
	caller, err := service.Authenticate(credentials)
	require.NoError(t, err)

	assert.ErrorIs(t, revokeToken(service, caller.ID, own.ID, false, true), app.ErrSubjectTokenNotFound)
	assert.ErrorIs(t, revokeToken(service, caller.ID, own.ID, true, true), app.ErrSubjectTokenNotFound)
	assert.ErrorIs(t, revokeToken(service, caller.ID, foreign.ID, false, true), app.ErrSubjectTokenNotFound)
	assert.ErrorIs(t, revokeToken(service, caller.ID, foreign.ID, true, true), app.ErrForbidden)
	assert.ErrorIs(t, revokeToken(service, own.ID, caller.ID, true, true), app.ErrInvalidToken)
	preserved, graceErr := getToken(service, caller.ID, own.ID, true)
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

	require.NoError(t, revokeToken(f.service, caller.ID, subject.ID, false, true))
	require.NoError(t, revokeToken(f.service, caller.ID, f.password.ID, false, true))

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
			results <- revokeToken(f.service, f.password.ID, subject.ID, false, true)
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
