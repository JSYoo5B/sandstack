package identity_test

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAuthenticationMethodsPrepareAllProofsAndIssueOnce(t *testing.T) {
	f := newAuthenticationFixture(t)
	proof, err := f.service.Authenticate(f.credentials)
	require.NoError(t, err)
	f.enableRules(t, "password", "token")
	before := *f.generated
	_, err = f.service.Authenticate(f.credentials)
	var insufficient app.InsufficientAuthMethodsError
	require.ErrorAs(t, err, &insufficient)
	assert.Equal(t, before, *f.generated, "an MFA challenge must not allocate a token or receipt")
	assert.ElementsMatch(t, []string{"password"}, insufficient.Methods)
	assert.NoError(t, f.service.Validate(proof.ID), "changing MFA rules does not revoke existing tokens")
	tokenProof := domain.TokenAuth{ID: proof.ID, Scope: f.credentials.Scope}

	issued, err := f.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods: []string{"password", "token", "password"}, Password: &f.credentials, Token: &tokenProof,
	})

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"password", "token"}, issued.Methods)
	assert.Equal(t, before+2, *f.generated, "all proofs precede one token issuance")
	assert.Equal(t, proof.ExpiresAt, issued.ExpiresAt)
	assert.Equal(t, proof.AuditID, issued.AuditChainID)
}

func TestAuthenticationEC2MarkerFailsBeforeReceiptAndMFAWithoutIssuance(t *testing.T) {
	f := newAuthenticationFixture(t)
	f.enableRules(t, "password", "token")
	for _, methods := range [][]string{
		{"ec2credential"}, {"password", "ec2credential"}, {"ec2credential", "password"},
	} {
		t.Run(fmt.Sprint(methods), func(t *testing.T) {
			before := *f.generated

			_, err := f.service.AuthenticateMethods(app.AuthenticationRequest{
				Methods: methods, Password: &f.credentials, ReceiptID: "invalid-receipt",
			})

			assert.EqualError(t, err, app.ErrInvalidCredentials.Error())
			assert.Equal(t, before, *f.generated, "marker failure allocates neither a token nor a receipt")
		})
	}
}

func (s *oauth1Suite) TestEC2MarkerRunsAtItsSelectedMethodPosition() {
	consumer := s.consumer()
	access := s.access(consumer, []app.OAuth1Role{{ID: app.ReaderRoleID}})
	password := domain.Credentials{User: domain.Selector{ID: app.AdminUserID}, Password: bootstrapAdminPassword}
	for _, test := range []struct {
		name     string
		methods  []string
		password string
		verified int
	}{
		{"marker first", []string{"ec2credential", "password", "oauth1"}, bootstrapAdminPassword, 0},
		{"marker last", []string{"password", "oauth1", "ec2credential"}, bootstrapAdminPassword, 1},
		{"failed password first", []string{"password", "oauth1", "ec2credential"}, "wrong-password", 0},
	} {
		s.Run(test.name, func() {
			proof := s.proof(consumer, access.ID, access.Secret, "")
			verify, called := proof.Verify, 0
			proof.Verify = func(clientSecret, tokenSecret string, now time.Time) error {
				called++
				return verify(clientSecret, tokenSecret, now)
			}
			password.Password = test.password

			_, err := s.service.AuthenticateMethods(app.AuthenticationRequest{
				Methods: test.methods, Password: &password, OAuth1: &proof,
			})

			s.EqualError(err, app.ErrInvalidCredentials.Error())
			s.Equal(test.verified, called)
		})
	}
}

func TestAuthenticationReceiptAddsMethodsWithoutLosingCredentialRestrictions(t *testing.T) {
	f := newAuthenticationFixture(t)
	passwordToken, err := f.service.Authenticate(f.credentials)
	require.NoError(t, err)
	expires := f.now.Add(10 * time.Minute)
	credential, secret, err := f.service.CreateApplicationCredential(passwordToken.ID, f.fixture.User.ID,
		domain.ApplicationCredentialRequest{Name: "receipt-client", Secret: "secret", ExpiresAt: &expires,
			AccessRules: []domain.AccessRule{{Service: "compute", Path: "/servers", Method: "GET"}}})
	require.NoError(t, err)
	f.enableRules(t, "password", "application_credential")
	_, err = f.service.Authenticate(f.credentials)
	var insufficient app.InsufficientAuthMethodsError
	require.ErrorAs(t, err, &insufficient)
	challenge, err := f.service.IssueAuthReceipt(insufficient.UserID, insufficient.Methods)
	require.NoError(t, err)
	proof := domain.ApplicationCredentialAuth{ID: credential.ID, Secret: secret}
	before := *f.generated
	_, err = f.service.AuthenticateApplicationCredential(proof)
	require.ErrorAs(t, err, &insufficient)
	_, err = f.service.AuthenticateOAuth2(credential.ID, secret)
	require.ErrorAs(t, err, &insufficient, "OAuth2 receives the challenge error without issuing a receipt")
	assert.Equal(t, before, *f.generated)

	issued, err := f.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods: []string{"application_credential"}, ApplicationCredential: &proof, ReceiptID: challenge.Receipt.ID,
	})

	require.NoError(t, err)
	require.NotNil(t, issued.ApplicationCredential)
	assert.Equal(t, credential.ID, issued.ApplicationCredential.ID)
	assert.True(t, issued.ApplicationCredential.Restricted())
	assert.Equal(t, credential.AccessRules, issued.ApplicationCredential.AccessRules)
	assert.Equal(t, credential.Roles, issued.Roles)
	assert.Equal(t, expires, issued.ExpiresAt, "receipt expiry does not cap token lifetime")
	assert.ElementsMatch(t, []string{"password", "application_credential"}, issued.Methods)
	_, err = f.service.AuthenticateToken(domain.TokenAuth{ID: issued.ID})
	assert.ErrorIs(t, err, app.ErrSubjectTokenNotFound, "a token with access rules is not a proof")
	plain, plainSecret, err := f.service.CreateApplicationCredential(passwordToken.ID, f.fixture.User.ID,
		domain.ApplicationCredentialRequest{Name: "receipt-client-without-rules", Secret: "secret"})
	require.NoError(t, err)
	delegated, err := f.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods:               []string{"application_credential"},
		ApplicationCredential: &domain.ApplicationCredentialAuth{ID: plain.ID, Secret: plainSecret},
		ReceiptID:             challenge.Receipt.ID,
	})
	require.NoError(t, err)
	_, err = f.service.AuthenticateToken(domain.TokenAuth{ID: delegated.ID})
	assert.ErrorIs(t, err, app.ErrDelegatedToken, "receipt methods do not make a delegated token primary")

	_, err = f.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods: []string{"application_credential"}, ApplicationCredential: &proof, ReceiptID: challenge.Receipt.ID,
	})
	require.NoError(t, err, "a successfully used receipt is reusable")
	*f.now = challenge.Receipt.ExpiresAt
	_, err = f.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods: []string{"application_credential"}, ApplicationCredential: &proof, ReceiptID: challenge.Receipt.ID,
	})
	assert.EqualError(t, err, "Could not find auth receipt: "+challenge.Receipt.ID+".", "receipt expiration is exclusive")
}

func TestAuthenticationRejectsConflictingUsersBeforeReceiptOrIssuance(t *testing.T) {
	f := newAuthenticationFixture(t)
	other, err := f.service.CreateUser(f.admin, map[string]any{"user": map[string]any{
		"name": "other-auth-user", "password": "other-password",
	}})
	require.NoError(t, err)
	otherProof, err := f.service.Authenticate(domain.Credentials{User: domain.Selector{ID: other.ID}, Password: "other-password"})
	require.NoError(t, err)
	tokenProof := domain.TokenAuth{ID: otherProof.ID}
	before := *f.generated

	_, err = f.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods: []string{"password", "token"}, Password: &f.credentials, Token: &tokenProof, ReceiptID: "invalid-receipt",
	})

	assert.EqualError(t, err, app.ErrInvalidCredentials.Error(), "the default profile masks custom Unauthorized details")
	assert.Equal(t, before, *f.generated)
}

func TestAuthenticationReceiptRequiresFreshProofAndCredentialContext(t *testing.T) {
	f := newAuthenticationFixture(t)
	passwordToken, err := f.service.Authenticate(f.credentials)
	require.NoError(t, err)
	credential, secret, err := f.service.CreateApplicationCredential(passwordToken.ID, f.fixture.User.ID,
		domain.ApplicationCredentialRequest{Name: "context-client", Secret: "secret"})
	require.NoError(t, err)
	f.enableRules(t, "password", "application_credential")
	_, err = f.service.AuthenticateApplicationCredential(domain.ApplicationCredentialAuth{ID: credential.ID, Secret: secret})
	var insufficient app.InsufficientAuthMethodsError
	require.ErrorAs(t, err, &insufficient)
	challenge, err := f.service.IssueAuthReceipt(insufficient.UserID, insufficient.Methods)
	require.NoError(t, err)

	_, err = f.service.AuthenticateMethods(app.AuthenticationRequest{Methods: []string{}, ReceiptID: challenge.Receipt.ID})
	assert.EqualError(t, err, app.ErrInvalidCredentials.Error())
	_, err = f.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods: []string{"password"}, Password: &f.credentials, ReceiptID: challenge.Receipt.ID,
	})
	assert.ErrorIs(t, err, app.ErrUnexpected, "receipt method names do not restore a credential binding")
	wrong := f.credentials
	wrong.Password = "wrong"
	_, err = f.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods: []string{"password"}, Password: &wrong, ReceiptID: "invalid-receipt",
	})
	assert.ErrorIs(t, err, app.ErrInvalidCredentials, "a failed proof precedes receipt validation")
	missingScope := domain.Scope{Project: domain.Selector{ID: "missing-project"}}
	_, err = f.service.AuthenticateMethods(app.AuthenticationRequest{Scope: &missingScope, ReceiptID: challenge.Receipt.ID})
	assert.ErrorIs(t, err, app.ErrInvalidCredentials, "scope lookup precedes the empty-method fresh-user check")
}

func TestAuthenticationMFAChallengeDoesNotConsumeTrust(t *testing.T) {
	f := newAuthenticationFixture(t)
	trustor, err := f.service.Authenticate(f.credentials)
	require.NoError(t, err)
	trustee, err := f.service.CreateUser(f.admin, map[string]any{"user": map[string]any{
		"name": "mfa-trustee", "password": "trustee-password",
		"options": map[string]any{"multi_factor_auth_rules": []any{[]any{"password", "token"}}},
	}})
	require.NoError(t, err)
	trust, err := f.service.CreateTrust(trustor.ID, map[string]any{"trust": map[string]any{
		"trustor_user_id": f.fixture.User.ID, "trustee_user_id": trustee.ID,
		"project_id": f.fixture.Project.ID, "impersonation": false, "remaining_uses": int64(1),
		"roles": []any{map[string]any{"name": "member"}},
	}})
	require.NoError(t, err)
	before := *f.generated

	_, err = f.service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: trustee.ID}, Password: "trustee-password", Scope: domain.Scope{TrustID: trust.ID},
	})

	var insufficient app.InsufficientAuthMethodsError
	require.ErrorAs(t, err, &insufficient)
	assert.Equal(t, trustee.ID, insufficient.UserID, "MFA checks the authenticated trustee")
	assert.Equal(t, before, *f.generated)
	current, err := f.service.GetTrust(trustor.ID, trust.ID)
	require.NoError(t, err)
	require.NotNil(t, current.RemainingUses)
	assert.EqualValues(t, 1, *current.RemainingUses)
}

func (s *oauth1Suite) TestMFAReceiptPreservesOAuth1ScopeAndRoles() {
	consumer := s.consumer()
	access := s.access(consumer, []app.OAuth1Role{{ID: app.ReaderRoleID}})
	_, err := s.service.UpdateUser(s.admin, app.AdminUserID, map[string]any{"user": map[string]any{
		"options": map[string]any{"multi_factor_auth_rules": []any{[]any{"password", "oauth1"}}},
	}})
	s.Require().NoError(err)
	password := domain.Credentials{User: domain.Selector{ID: app.AdminUserID}, Password: bootstrapAdminPassword}
	_, err = s.service.Authenticate(password)
	var insufficient app.InsufficientAuthMethodsError
	s.Require().ErrorAs(err, &insufficient)
	challenge, err := s.service.IssueAuthReceipt(insufficient.UserID, insufficient.Methods)
	s.Require().NoError(err)
	proof := s.proof(consumer, access.ID, access.Secret, "")
	requested := domain.Scope{System: true}

	issued, err := s.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods: []string{"oauth1"}, OAuth1: &proof, OAuth1Scope: &requested, ReceiptID: challenge.Receipt.ID,
	})

	s.Require().NoError(err)
	s.Require().NotNil(issued.OAuth1)
	s.Equal(access.ID, issued.OAuth1.AccessTokenID)
	s.Require().NotNil(issued.Project)
	s.Equal(access.ProjectID, issued.Project.ID)
	s.False(issued.System, "current OAuth1 proof replaces the requested system scope")
	s.Equal([]domain.Role{readerRole}, issued.Roles)
	s.ElementsMatch([]string{"password", "oauth1"}, issued.Methods)
}

func (s *oauth1Suite) TestMixedOAuthAndCredentialUsesOAuthRolesWithCredentialMetadata() {
	err := s.service.CreateGrant(s.admin, app.Grant{
		UserID: app.AdminUserID, ProjectID: app.AdminProjectID, RoleID: app.ServiceRoleID,
	})
	s.Require().NoError(err)
	expires := s.now.Add(5 * time.Minute)
	credential, secret, err := s.service.CreateApplicationCredential(s.admin, app.AdminUserID,
		domain.ApplicationCredentialRequest{Name: "mixed-context", Secret: "credential-secret", ExpiresAt: &expires,
			Roles:       []domain.Selector{{ID: app.ServiceRoleID}},
			AccessRules: []domain.AccessRule{{Service: "compute", Path: "/servers", Method: "GET"}}})
	s.Require().NoError(err)
	consumer := s.consumer()
	access := s.access(consumer, []app.OAuth1Role{{ID: app.ReaderRoleID}})
	proof := s.proof(consumer, access.ID, access.Secret, "")
	credentialProof := domain.ApplicationCredentialAuth{ID: credential.ID, Secret: secret}

	issued, err := s.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods:               []string{"application_credential", "oauth1"},
		ApplicationCredential: &credentialProof, OAuth1: &proof,
	})

	s.Require().NoError(err)
	s.Equal([]domain.Role{readerRole}, issued.Roles,
		"OAuth roles take precedence even when the credential's role subset is disjoint")
	s.Require().NotNil(issued.ApplicationCredential)
	s.Equal(credential.ID, issued.ApplicationCredential.ID)
	s.Equal(credential.Roles, issued.ApplicationCredential.Roles)
	s.Equal(credential.AccessRules, issued.ApplicationCredential.AccessRules)
	s.Equal(expires.Truncate(time.Second), issued.ExpiresAt)
	s.Require().NotNil(issued.OAuth1)
	s.Equal(access.ID, issued.OAuth1.AccessTokenID)
}

func (s *oauth1Suite) TestReceiptCarriedOAuthMethodWithoutBindingRemainsDelegated() {
	consumer := s.consumer()
	access := s.access(consumer, []app.OAuth1Role{{ID: app.ReaderRoleID}})
	_, err := s.service.UpdateUser(s.admin, app.AdminUserID, map[string]any{"user": map[string]any{
		"options": map[string]any{"multi_factor_auth_rules": []any{[]any{"password", "oauth1"}}},
	}})
	s.Require().NoError(err)
	_, err = s.service.AuthenticateOAuth1(s.proof(consumer, access.ID, access.Secret, ""), domain.Scope{})
	var insufficient app.InsufficientAuthMethodsError
	s.Require().ErrorAs(err, &insufficient)
	challenge, err := s.service.IssueAuthReceipt(insufficient.UserID, insufficient.Methods)
	s.Require().NoError(err)
	password := domain.Credentials{User: domain.Selector{ID: app.AdminUserID}, Password: bootstrapAdminPassword}

	issued, err := s.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods: []string{"password"}, Password: &password, ReceiptID: challenge.Receipt.ID,
	})

	s.Require().NoError(err)
	s.Nil(issued.OAuth1, "receipt method names do not restore an OAuth access-token binding")
	s.ElementsMatch([]string{"password", "oauth1"}, issued.Methods)
	_, err = s.service.AuthenticateToken(domain.TokenAuth{ID: issued.ID})
	s.ErrorIs(err, app.ErrDelegatedToken)
}

func TestAuthenticationReceiptRecoversUnlistedCredentialAfterMFA(t *testing.T) {
	f := newAuthenticationFixture(t)
	passwordToken, err := f.service.Authenticate(f.credentials)
	require.NoError(t, err)
	expires := f.now.Add(10 * time.Minute)
	credential, secret, err := f.service.CreateApplicationCredential(passwordToken.ID, f.fixture.User.ID,
		domain.ApplicationCredentialRequest{Name: "unlisted-context", Secret: "credential-secret", ExpiresAt: &expires})
	require.NoError(t, err)
	f.enableRules(t, "password", "application_credential")
	_, err = f.service.AuthenticateApplicationCredential(domain.ApplicationCredentialAuth{ID: credential.ID, Secret: secret})
	var insufficient app.InsufficientAuthMethodsError
	require.ErrorAs(t, err, &insufficient)
	challenge, err := f.service.IssueAuthReceipt(insufficient.UserID, insufficient.Methods)
	require.NoError(t, err)
	password := f.credentials
	password.Scope = domain.Scope{Unscoped: true}
	unlisted := app.ApplicationCredentialContext{ID: credential.ID, IDPresent: true}
	unusedProof := domain.ApplicationCredentialAuth{ID: credential.ID, Secret: "ignored-wrong-secret"}

	issued, err := f.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods: []string{"password"}, Password: &password,
		ApplicationCredential: &unusedProof, ApplicationCredentialContext: &unlisted, ReceiptID: challenge.Receipt.ID,
	})

	require.NoError(t, err)
	assert.True(t, issued.Unscoped(), "an unlisted credential ID does not force its stored project")
	require.NotNil(t, issued.ApplicationCredential)
	assert.Equal(t, credential.ID, issued.ApplicationCredential.ID)
	assert.Equal(t, expires, issued.ExpiresAt)
	assert.ElementsMatch(t, []string{"password", "application_credential"}, issued.Methods)

	unlisted.ID = "missing-credential"
	f.enableRules(t, "password", "application_credential", "oauth1")
	_, err = f.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods: []string{"password"}, Password: &password,
		ApplicationCredentialContext: &unlisted, ReceiptID: challenge.Receipt.ID,
	})
	require.ErrorAs(t, err, &insufficient, "MFA failure precedes hydration of the unlisted ID")
	f.enableRules(t, "password", "application_credential")
	_, err = f.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods: []string{"password"}, Password: &password,
		ApplicationCredentialContext: &unlisted, ReceiptID: challenge.Receipt.ID,
	})
	assert.EqualError(t, err, "Could not find Application Credential: missing-credential.")

	unlisted.ID = ""
	_, err = f.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods: []string{"password"}, Password: &password,
		ApplicationCredentialContext: &unlisted, ReceiptID: challenge.Receipt.ID,
	})
	assert.EqualError(t, err, "Could not find Application Credential: .", "an empty ID is looked up after MFA")
	unlisted.ID = nil
	issued, err = f.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods: []string{"password"}, Password: &password,
		ApplicationCredentialContext: &unlisted, ReceiptID: challenge.Receipt.ID,
	})
	require.NoError(t, err)
	assert.Nil(t, issued.ApplicationCredential, "an explicit null ID recovers context without a binding")
	assert.True(t, issued.Unscoped())
	_, err = f.service.AuthenticateToken(domain.TokenAuth{ID: issued.ID})
	assert.ErrorIs(t, err, app.ErrDelegatedToken, "an unbound delegated method remains forbidden as token proof")

	f.enableRules(t, "password", "application_credential", "oauth1")
	for _, context := range []struct {
		name    string
		value   app.ApplicationCredentialContext
		message string
	}{
		{name: "missing ID", value: app.ApplicationCredentialContext{}},
		{name: "nonobject payload", value: app.ApplicationCredentialContext{InvalidPayloadMessage: "'NoneType' object is not subscriptable"},
			message: "'NoneType' object is not subscriptable"},
	} {
		t.Run(context.name, func(t *testing.T) {
			_, err := f.service.AuthenticateMethods(app.AuthenticationRequest{
				Methods: []string{"password"}, Password: &password,
				ApplicationCredentialContext: &context.value, ReceiptID: challenge.Receipt.ID,
			})
			if context.message == "" {
				assert.ErrorIs(t, err, app.ErrUnexpected, "missing key fails before insufficient MFA")
			} else {
				assert.EqualError(t, err, context.message)
				assert.ErrorIs(t, err, app.ErrValidation)
			}
		})
	}
	unlisted.ID = true
	_, err = f.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods: []string{"password"}, Password: &password,
		ApplicationCredentialContext: &unlisted, ReceiptID: challenge.Receipt.ID,
	})
	require.ErrorAs(t, err, &insufficient, "non-string IDs are not examined before MFA")
	f.enableRules(t, "password", "application_credential")
	_, err = f.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods: []string{"password"}, Password: &password,
		ApplicationCredentialContext: &unlisted, ReceiptID: challenge.Receipt.ID,
	})
	assert.ErrorIs(t, err, app.ErrUnexpected, "non-string ID binding uses the documented memory-profile error")

	f.enableRules(t, "password")
	invalidUnused := app.ApplicationCredentialContext{InvalidPayloadMessage: "'NoneType' object is not subscriptable"}
	_, err = f.service.AuthenticateMethods(app.AuthenticationRequest{
		Methods: []string{"password"}, Password: &password, ApplicationCredentialContext: &invalidUnused,
	})
	require.NoError(t, err, "unused unlisted payloads are ignored when merged methods do not require them")
}

type authenticationFixture struct {
	service     *app.Service
	fixture     domain.Fixture
	credentials domain.Credentials
	admin       string
	now         *time.Time
	generated   *int
}

func newAuthenticationFixture(t *testing.T) authenticationFixture {
	t.Helper()
	fixture, credentials := testIdentity()
	now := time.Date(2026, 12, 8, 2, 0, 0, 0, time.UTC)
	generated, identifiers := 0, 0
	service, err := app.New(app.Bootstrap{Fixture: fixture, FixturePassword: credentials.Password}, time.Hour,
		func() time.Time { return now }, func() string { generated++; return fmt.Sprintf("entropy-%d", generated) },
		store.NewResources(), store.New(), store.NewApplicationCredentials(), bytes.NewReader(sequentialBytes(2048)))
	require.NoError(t, err)
	service.WithResourceIDs(func() string { identifiers++; return fmt.Sprintf("auth-user-%d", identifiers) })
	admin, err := service.IssueAdminToken(false)
	require.NoError(t, err)
	return authenticationFixture{service: service, fixture: fixture, credentials: credentials,
		admin: admin.ID, now: &now, generated: &generated}
}

func (f authenticationFixture) enableRules(t *testing.T, methods ...string) {
	t.Helper()
	rule := make([]any, len(methods))
	for i, method := range methods {
		rule[i] = method
	}
	_, err := f.service.UpdateUser(f.admin, f.fixture.User.ID, map[string]any{"user": map[string]any{
		"options": map[string]any{"multi_factor_auth_rules": []any{rule}},
	}})
	require.NoError(t, err)
}
