package identity_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/policies/base.py#L95-L105
func TestGetTokenReturnsTheSubjectsOriginalMetadataForSameUser(t *testing.T) {
	fixture, credentials := testIdentity()
	now := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	sequence := 0
	service := newService(fixture, credentials.Password, time.Hour,
		func() time.Time { return now }, func() string {
			sequence++
			return fmt.Sprintf("entropy-%d", sequence)
		}, store.New(), store.NewApplicationCredentials(), nil,
	)
	subject, err := service.Authenticate(credentials)
	require.NoError(t, err)
	now = now.Add(time.Minute)
	caller, err := service.Authenticate(credentials)
	require.NoError(t, err)
	require.NotEqual(t, subject.AuditID, caller.AuditID)
	require.NotEqual(t, subject.IssuedAt, caller.IssuedAt)

	first, firstErr := getToken(service, caller.ID, subject.ID, false)
	now = now.Add(time.Minute)
	repeated, repeatErr := getToken(service, caller.ID, subject.ID, false)
	self, selfErr := getToken(service, subject.ID, subject.ID, false)

	require.NoError(t, firstErr)
	require.NoError(t, repeatErr)
	require.NoError(t, selfErr)
	assert.Equal(t, subject, first)
	assert.Equal(t, subject, repeated)
	assert.Equal(t, subject, self)
}

func TestGetTokenValidatesCallerThenSubjectBeforeCheckingOwnership(t *testing.T) {
	service, _, credentials, second := newMultiFixtureService(t)
	caller, err := service.Authenticate(credentials)
	require.NoError(t, err)
	foreign, err := service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: second.User.ID}, Scope: projectScope(domain.Selector{ID: second.Project.ID}),
		Password: secondPassword,
	})
	require.NoError(t, err)

	_, foreignErr := getToken(service, caller.ID, foreign.ID, false)
	_, missingErr := getToken(service, caller.ID, "unknown-token", false)
	_, emptyErr := getToken(service, caller.ID, "", false)
	assert.ErrorIs(t, foreignErr, app.ErrForbidden)
	assert.ErrorIs(t, missingErr, app.ErrSubjectTokenNotFound)
	assert.ErrorIs(t, emptyErr, app.ErrEmptySubjectToken)

	service.InvalidateToken(foreign.ID)
	_, revokedForeignErr := getToken(service, caller.ID, foreign.ID, true)
	assert.ErrorIs(t, revokedForeignErr, app.ErrSubjectTokenNotFound)
	service.InvalidateToken(caller.ID)
	for _, invalidCaller := range []string{"", "unknown-token", caller.ID} {
		for _, subject := range []string{"", "unknown-token", foreign.ID} {
			result, invalidErr := getToken(service, invalidCaller, subject, true)

			assert.ErrorIs(t, invalidErr, app.ErrInvalidToken)
			assert.Zero(t, result)
		}
	}
}

// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/conf/token.py#L135-L144
// https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/token/provider.py#L197-L218
func TestGetTokenAllowsExpiredSubjectsOnlyWithinTheGraceWindow(t *testing.T) {
	f := newCredentialFixture(t, nil)
	_, credentials := testIdentity()
	*f.now = f.password.ExpiresAt
	caller, err := f.service.Authenticate(credentials)
	require.NoError(t, err)

	_, normalErr := getToken(f.service, caller.ID, f.password.ID, false)
	assert.ErrorIs(t, normalErr, app.ErrSubjectTokenNotFound)
	assert.ErrorIs(t, f.service.Validate(f.password.ID), app.ErrInvalidToken)
	inGrace, graceErr := getToken(f.service, caller.ID, f.password.ID, true)
	require.NoError(t, graceErr)
	assert.Equal(t, f.password, inGrace)
	_, expiredCallerErr := getToken(f.service, f.password.ID, caller.ID, true)
	assert.ErrorIs(t, expiredCallerErr, app.ErrInvalidToken)

	*f.now = f.password.ExpiresAt.Add(domain.AllowExpiredTokenWindow - time.Nanosecond)
	lastCaller, err := f.service.Authenticate(credentials)
	require.NoError(t, err)
	last, lastErr := getToken(f.service, lastCaller.ID, f.password.ID, true)
	require.NoError(t, lastErr)
	assert.Equal(t, f.password, last)
	*f.now = f.password.ExpiresAt.Add(domain.AllowExpiredTokenWindow)
	_, boundaryErr := getToken(f.service, lastCaller.ID, f.password.ID, true)
	assert.ErrorIs(t, boundaryErr, app.ErrSubjectTokenNotFound)
}

func TestGetTokenAcceptsApplicationCredentialSubjectsAndCallersWithoutExposingStoredSlices(t *testing.T) {
	f := newCredentialFixture(t, sequentialBytes(96))
	description := "credential metadata"
	expiresAt := f.now.Add(2 * time.Hour)
	unrestricted := false
	credential, secret, err := f.service.CreateApplicationCredential(f.password.ID, f.fixture.User.ID,
		domain.ApplicationCredentialRequest{
			Name: "token-reader", Description: &description, ExpiresAt: &expiresAt, Unrestricted: &unrestricted,
		})
	require.NoError(t, err)
	subject, err := f.service.AuthenticateApplicationCredential(domain.ApplicationCredentialAuth{
		ID: credential.ID, Secret: secret,
	})
	require.NoError(t, err)

	read, readErr := getToken(f.service, f.password.ID, subject.ID, false)
	password, passwordErr := getToken(f.service, subject.ID, f.password.ID, false)

	require.NoError(t, readErr)
	require.NoError(t, passwordErr)
	assert.Equal(t, subject, read)
	assert.Equal(t, f.password, password)
	require.NotNil(t, read.ApplicationCredential)
	read.ApplicationCredential.Roles[0].Name = "changed"
	read.ApplicationCredential.SecretSalt[0] ^= 0xff
	read.ApplicationCredential.SecretHash[0] ^= 0xff
	*read.ApplicationCredential.Description = "changed"
	*read.ApplicationCredential.ExpiresAt = time.Time{}
	*read.ApplicationCredential.Unrestricted = true

	again, err := getToken(f.service, f.password.ID, subject.ID, false)
	require.NoError(t, err)
	// Only application credential responses resolve the role records.
	credential.RoleRecords = nil
	assert.Equal(t, credential, *again.ApplicationCredential)
	_, err = f.service.AuthenticateApplicationCredential(domain.ApplicationCredentialAuth{ID: credential.ID, Secret: secret})
	assert.NoError(t, err)
}

func TestGetTokenCannotReviveDeletedCredentialsOrResetTokens(t *testing.T) {
	f := newCredentialFixture(t, sequentialBytes(96))
	credential, secret, err := f.service.CreateApplicationCredential(f.password.ID, f.fixture.User.ID,
		domain.ApplicationCredentialRequest{Name: "revoked"})
	require.NoError(t, err)
	subject, err := f.service.AuthenticateApplicationCredential(domain.ApplicationCredentialAuth{
		ID: credential.ID, Secret: secret,
	})
	require.NoError(t, err)
	require.NoError(t, f.service.DeleteApplicationCredential(f.password.ID, f.fixture.User.ID, credential.ID))

	_, subjectErr := getToken(f.service, f.password.ID, subject.ID, true)
	_, callerErr := getToken(f.service, subject.ID, f.password.ID, true)
	assert.Equal(t, app.SubjectTokenError{
		Message: "Could not find Application Credential: " + credential.ID + ".",
	}, subjectErr)
	assert.ErrorIs(t, callerErr, app.ErrInvalidToken)
	f.service.Reset()
	_, credentials := testIdentity()
	fresh, err := f.service.Authenticate(credentials)
	require.NoError(t, err)
	_, resetErr := getToken(f.service, fresh.ID, f.password.ID, true)
	assert.ErrorIs(t, resetErr, app.ErrSubjectTokenNotFound)
}

func TestGetTokenCanReadAnExpiredApplicationCredentialTokenDuringGrace(t *testing.T) {
	f := newCredentialFixture(t, sequentialBytes(96))
	expiresAt := f.now.Add(time.Minute)
	credential, secret, err := f.service.CreateApplicationCredential(f.password.ID, f.fixture.User.ID,
		domain.ApplicationCredentialRequest{Name: "short-lived", ExpiresAt: &expiresAt})
	require.NoError(t, err)
	subject, err := f.service.AuthenticateApplicationCredential(domain.ApplicationCredentialAuth{
		ID: credential.ID, Secret: secret,
	})
	require.NoError(t, err)
	require.Equal(t, expiresAt, subject.ExpiresAt)
	*f.now = expiresAt

	_, normalErr := getToken(f.service, f.password.ID, subject.ID, false)
	grace, graceErr := getToken(f.service, f.password.ID, subject.ID, true)

	assert.ErrorIs(t, normalErr, app.ErrSubjectTokenNotFound)
	require.NoError(t, graceErr)
	assert.Equal(t, subject, grace)
	_, authErr := f.service.AuthenticateApplicationCredential(domain.ApplicationCredentialAuth{
		ID: credential.ID, Secret: secret,
	})
	assert.ErrorIs(t, authErr, app.ErrInvalidCredentials)
}
