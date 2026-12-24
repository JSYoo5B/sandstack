package identity_test

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/identity/core.py#L1678-L1710
func TestChangePasswordRevokesUserTokensAndPreservesOtherUsersAndCredentials(t *testing.T) {
	now := time.Date(2026, time.December, 24, 0, 0, 0, 0, time.UTC)
	service, primary, credentials, second := newMultiFixtureServiceAt(t, func() time.Time { return now })
	original, err := service.Authenticate(credentials)
	require.NoError(t, err)
	secondCredentials := domain.Credentials{
		User: domain.Selector{ID: second.User.ID}, Scope: projectScope(domain.Selector{ID: second.Project.ID}),
		Password: secondPassword,
	}
	otherUser, err := service.Authenticate(secondCredentials)
	require.NoError(t, err)
	credential, secret, err := service.CreateApplicationCredential(original.ID, primary.User.ID,
		domain.ApplicationCredentialRequest{Name: "survives-password-change"})
	require.NoError(t, err)
	credentialAuth := domain.ApplicationCredentialAuth{ID: credential.ID, Secret: secret}
	applicationToken, err := service.AuthenticateApplicationCredential(credentialAuth)
	require.NoError(t, err)
	const newPassword = "changed-password"

	require.NoError(t, service.ChangePassword(primary.User.ID, credentials.Password, newPassword))

	assert.ErrorIs(t, service.Validate(original.ID), app.ErrInvalidToken)
	assert.ErrorIs(t, service.Validate(applicationToken.ID), app.ErrInvalidToken)
	assert.NoError(t, service.Validate(otherUser.ID))
	_, oldErr := service.Authenticate(credentials)
	assert.ErrorIs(t, oldErr, app.ErrInvalidCredentials)
	credentials.Password = newPassword
	now = now.Add(time.Second)
	fresh, err := service.Authenticate(credentials)
	require.NoError(t, err)
	stored, credentialErr := service.GetApplicationCredential(fresh.ID, primary.User.ID, credential.ID)
	require.NoError(t, credentialErr)
	assert.Equal(t, credential, stored)
	applicationFresh, applicationErr := service.AuthenticateApplicationCredential(credentialAuth)
	require.NoError(t, applicationErr)
	assert.NoError(t, service.Validate(applicationFresh.ID))
	_, otherAuthErr := service.Authenticate(secondCredentials)
	assert.NoError(t, otherAuthErr)

	// A successful same-password update still revokes already-issued tokens.
	require.NoError(t, service.ChangePassword(primary.User.ID, newPassword, newPassword))
	assert.ErrorIs(t, service.Validate(fresh.ID), app.ErrInvalidToken)
	assert.ErrorIs(t, service.Validate(applicationFresh.ID), app.ErrInvalidToken)
	assert.NoError(t, service.Validate(otherUser.ID))
}

func TestChangePasswordRejectsWrongProofWithoutChangingState(t *testing.T) {
	f := newCredentialFixture(t, nil)

	wrongErr := f.service.ChangePassword(f.fixture.User.ID, "wrong-password", "changed")
	unknownErr := f.service.ChangePassword("missing-user", "password", "changed")

	assert.ErrorIs(t, wrongErr, app.ErrInvalidCredentials)
	assert.ErrorIs(t, unknownErr, app.ErrInvalidCredentials)
	assert.NoError(t, f.service.Validate(f.password.ID))
	_, credentials := testIdentity()
	_, originalErr := f.service.Authenticate(credentials)
	assert.NoError(t, originalErr)
	credentials.Password = "changed"
	_, changedErr := f.service.Authenticate(credentials)
	assert.ErrorIs(t, changedErr, app.ErrInvalidCredentials)
}

func TestChangePasswordRemovesRetainedExpiredUserTokens(t *testing.T) {
	f := newCredentialFixture(t, nil)
	*f.now = f.password.ExpiresAt

	require.NoError(t, f.service.ChangePassword(f.fixture.User.ID, "password", "changed"))
	_, credentials := testIdentity()
	credentials.Password = "changed"
	*f.now = f.now.Add(time.Second)
	fresh, err := f.service.Authenticate(credentials)
	require.NoError(t, err)
	_, oldErr := getToken(f.service, fresh.ID, f.password.ID, true)

	assert.ErrorIs(t, oldErr, app.ErrSubjectTokenNotFound)
}

func TestChangePasswordSupportsEmptyPasswords(t *testing.T) {
	f := newCredentialFixture(t, nil)

	require.NoError(t, f.service.ChangePassword(f.fixture.User.ID, "password", ""))
	_, credentials := testIdentity()
	credentials.Password = ""
	emptyToken, emptyErr := f.service.Authenticate(credentials)

	require.NoError(t, emptyErr)
	require.NoError(t, f.service.ChangePassword(f.fixture.User.ID, "", "restored"))
	assert.ErrorIs(t, f.service.Validate(emptyToken.ID), app.ErrInvalidToken)
	_, emptyErr = f.service.Authenticate(credentials)
	assert.ErrorIs(t, emptyErr, app.ErrInvalidCredentials)
	credentials.Password = "restored"
	_, restoredErr := f.service.Authenticate(credentials)
	assert.NoError(t, restoredErr)
}

// https://github.com/pyca/bcrypt/blob/5.0.0/README.rst#L117-L126
func TestChangePasswordPreservesNULBytesAndFollowingPasswordBytes(t *testing.T) {
	f := newCredentialFixture(t, nil)
	password := "before\x00after"
	require.NoError(t, f.service.ChangePassword(f.fixture.User.ID, "password", password))
	_, credentials := testIdentity()
	credentials.Password = password

	_, literalErr := f.service.Authenticate(credentials)
	require.NoError(t, literalErr)
	credentials.Password = "before"
	_, truncatedErr := f.service.Authenticate(credentials)
	assert.ErrorIs(t, truncatedErr, app.ErrInvalidCredentials)
	credentials.Password = "before\x00different"
	_, differentErr := f.service.Authenticate(credentials)
	assert.ErrorIs(t, differentErr, app.ErrInvalidCredentials)
	assert.ErrorIs(t, f.service.ChangePassword(f.fixture.User.ID, "before", "changed"), app.ErrInvalidCredentials)
	require.NoError(t, f.service.ChangePassword(f.fixture.User.ID, password, "next\x00value"))
	credentials.Password = "next\x00value"
	_, changedErr := f.service.Authenticate(credentials)
	assert.NoError(t, changedErr)
}

func TestPasswordsUseBcryptCyclicKeyEquivalenceForNULInputs(t *testing.T) {
	for _, test := range []struct {
		name     string
		stored   string
		provided string
		matches  bool
	}{
		{name: "empty and NUL", stored: "", provided: "\x00", matches: true},
		{name: "repeated terminated key", stored: "abc", provided: "abc\x00abc", matches: true},
		{
			name: "repeated key fills 72 bytes", stored: "abc",
			provided: strings.Repeat("abc\x00", 18), matches: true,
		},
		{
			name: "terminator fills final byte", stored: strings.Repeat("a", 71),
			provided: strings.Repeat("a", 71) + "\x00", matches: true,
		},
		{name: "additional NUL changes period", stored: "abc", provided: "abc\x00"},
		{name: "different suffix after NUL", stored: "abc\x00x", provided: "abc\x00y"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newCredentialFixture(t, nil)
			require.NoError(t, f.service.ChangePassword(f.fixture.User.ID, "password", test.stored))
			_, credentials := testIdentity()
			credentials.Password = test.provided

			_, authErr := f.service.Authenticate(credentials)
			changeErr := f.service.ChangePassword(f.fixture.User.ID, test.provided, "next-password")

			if test.matches {
				assert.NoError(t, authErr)
				assert.NoError(t, changeErr)
			} else {
				assert.ErrorIs(t, authErr, app.ErrInvalidCredentials)
				assert.ErrorIs(t, changeErr, app.ErrInvalidCredentials)
			}
		})
	}
}

func TestPasswordsMatchTheFirst72UTF8BytesForInitialAndChangedValues(t *testing.T) {
	fixture, credentials := testIdentity()
	prefix := strings.Repeat("x", 71)
	initial := prefix + "é" + "initial suffix"
	equivalent := prefix + "ê" + "different suffix"
	require.Equal(t, []byte(initial)[:72], []byte(equivalent)[:72])
	service := newService(fixture, initial, time.Hour, time.Now, func() string { return "entropy" },
		store.New(), store.NewApplicationCredentials(), nil)
	credentials.Password = equivalent

	_, initialErr := service.Authenticate(credentials)
	require.NoError(t, initialErr)
	credentials.Password = prefix + "Ω"
	_, differentErr := service.Authenticate(credentials)
	assert.ErrorIs(t, differentErr, app.ErrInvalidCredentials)

	newPrefix := strings.Repeat("z", 71)
	require.NoError(t, service.ChangePassword(fixture.User.ID, equivalent, newPrefix+"é"+"changed suffix"))
	credentials.Password = newPrefix + "ê" + "another suffix"
	_, changedErr := service.Authenticate(credentials)
	assert.NoError(t, changedErr)
	credentials.Password = newPrefix + "Ω"
	_, changedDifferentErr := service.Authenticate(credentials)
	assert.ErrorIs(t, changedDifferentErr, app.ErrInvalidCredentials)
}

func TestResetRestoresThePrimaryPasswordAndRemovesCreatedFixtures(t *testing.T) {
	service, primary, credentials, second := newMultiFixtureService(t)
	require.NoError(t, service.ChangePassword(primary.User.ID, credentials.Password, "changed-primary"))
	require.NoError(t, service.ChangePassword(second.User.ID, secondPassword, "changed-secondary"))

	service.Reset()

	_, primaryErr := service.Authenticate(credentials)
	assert.NoError(t, primaryErr)
	credentials.Password = "changed-primary"
	_, changedPrimaryErr := service.Authenticate(credentials)
	assert.ErrorIs(t, changedPrimaryErr, app.ErrInvalidCredentials)
	for _, secret := range []string{secondPassword, "changed-secondary"} {
		_, secondErr := service.Authenticate(domain.Credentials{
			User: domain.Selector{ID: second.User.ID}, Scope: projectScope(domain.Selector{ID: second.Project.ID}),
			Password: secret,
		})
		assert.ErrorIs(t, secondErr, app.ErrInvalidCredentials)
	}
}

func TestConcurrentPasswordAuthenticationCannotOutliveTheChangeUsingOldProof(t *testing.T) {
	f := newCredentialFixture(t, nil)
	_, credentials := testIdentity()
	const attempts = 32
	type authResult struct {
		token domain.Token
		err   error
	}
	results := make(chan authResult, attempts)
	changeResult := make(chan error, 1)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for range attempts {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			token, err := f.service.Authenticate(credentials)
			results <- authResult{token: token, err: err}
		}()
	}
	workers.Add(1)
	go func() {
		defer workers.Done()
		<-start
		changeResult <- f.service.ChangePassword(f.fixture.User.ID, credentials.Password, "changed")
	}()

	close(start)
	workers.Wait()
	close(results)
	require.NoError(t, <-changeResult)
	for result := range results {
		if result.err != nil {
			assert.ErrorIs(t, result.err, app.ErrInvalidCredentials)
			continue
		}
		assert.ErrorIs(t, f.service.Validate(result.token.ID), app.ErrInvalidToken)
	}
	assert.ErrorIs(t, f.service.Validate(f.password.ID), app.ErrInvalidToken)
	credentials.Password = "changed"
	*f.now = f.now.Add(time.Second)
	fresh, err := f.service.Authenticate(credentials)
	require.NoError(t, err)
	assert.NoError(t, f.service.Validate(fresh.ID))
}
