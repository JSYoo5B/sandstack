package identity_test

import (
	"errors"
	"testing"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOAuth2ReportsConfiguredTTLWithoutChangingApplicationCredentialProof(t *testing.T) {
	f := newCredentialFixture(t, sequentialBytes(96))
	f.service.WithResourceIDs(func() string { return "oauth2-access-rule" })
	expiresAt := f.now.Add(5 * time.Minute)
	credential, secret, err := f.service.CreateApplicationCredential(f.password.ID, f.fixture.User.ID,
		domain.ApplicationCredentialRequest{
			Name: "oauth2-client", ExpiresAt: &expiresAt,
			AccessRules: []domain.AccessRule{{Service: "compute", Path: "/servers/*", Method: "GET"}},
		})
	require.NoError(t, err)
	before, err := f.service.GetApplicationCredential(f.password.ID, f.fixture.User.ID, credential.ID)
	require.NoError(t, err)

	result, err := f.service.AuthenticateOAuth2(credential.ID, secret)

	require.NoError(t, err)
	assert.Equal(t, 3600, result.ExpiresIn)
	assert.Equal(t, expiresAt, result.Token.ExpiresAt)
	assert.Equal(t, 5*time.Minute, result.Token.ExpiresAt.Sub(result.Token.IssuedAt))
	assert.Equal(t, []string{"application_credential"}, result.Token.Methods)
	require.NotNil(t, result.Token.ApplicationCredential)
	assert.Equal(t, before.ID, result.Token.ApplicationCredential.ID)
	assert.Equal(t, before.Roles, result.Token.Roles)
	assert.Equal(t, before.AccessRules, result.Token.ApplicationCredential.AccessRules)
	assert.True(t, result.Token.ApplicationCredential.Restricted())
	result.Token.ApplicationCredential.Roles[0].Name = "caller"
	result.Token.ApplicationCredential.AccessRules[0].Path = "/caller"
	after, err := f.service.GetApplicationCredential(f.password.ID, f.fixture.User.ID, credential.ID)
	require.NoError(t, err)
	assert.Equal(t, before, after)
	require.NoError(t, f.service.Validate(result.Token.ID))

	*f.now = expiresAt

	assert.ErrorIs(t, f.service.Validate(result.Token.ID), app.ErrInvalidToken)
	expired, err := f.service.AuthenticateOAuth2(credential.ID, secret)
	assert.ErrorIs(t, err, app.ErrInvalidCredentials)
	var authentication app.AuthenticationError
	require.ErrorAs(t, err, &authentication)
	assert.Equal(t, "The request you have made requires authentication.", authentication.Message)
	assert.Empty(t, expired.Token.ID)
	assert.Zero(t, expired.ExpiresIn)
}

func TestOAuth2LeavesApplicationCredentialAuthenticationErrorsUnchanged(t *testing.T) {
	f := newCredentialFixture(t, sequentialBytes(96))
	credential, _, err := f.service.CreateApplicationCredential(f.password.ID, f.fixture.User.ID,
		domain.ApplicationCredentialRequest{Name: "oauth2-client"})
	require.NoError(t, err)

	missing, missingErr := f.service.AuthenticateOAuth2("missing", "secret")
	wrong, wrongErr := f.service.AuthenticateOAuth2(credential.ID, "wrong-secret")

	assert.ErrorIs(t, missingErr, app.ErrApplicationCredentialNotFound)
	assert.ErrorIs(t, wrongErr, app.ErrInvalidCredentials)
	assert.Empty(t, missing.Token.ID)
	assert.Empty(t, wrong.Token.ID)
	assert.Zero(t, missing.ExpiresIn)
	assert.Zero(t, wrong.ExpiresIn)
}

func TestOAuth2ReceiptContinuationPreservesSharedProofAndErrorOrdering(t *testing.T) {
	f := newAuthenticationFixture(t)
	password, err := f.service.Authenticate(f.credentials)
	require.NoError(t, err)
	expires := f.now.Add(10 * time.Minute)
	credential, secret, err := f.service.CreateApplicationCredential(password.ID, f.fixture.User.ID,
		domain.ApplicationCredentialRequest{Name: "oauth2-receipt", Secret: "client-secret", ExpiresAt: &expires})
	require.NoError(t, err)
	f.enableRules(t, "password", "application_credential")
	_, err = f.service.Authenticate(f.credentials)
	var insufficient app.InsufficientAuthMethodsError
	require.ErrorAs(t, err, &insufficient)
	challenge, err := f.service.IssueAuthReceipt(insufficient.UserID, insufficient.Methods)
	require.NoError(t, err)
	before := *f.generated
	_, err = f.service.AuthenticateOAuth2(credential.ID, secret)
	require.ErrorAs(t, err, &insufficient)
	assert.Equal(t, before, *f.generated, "OAuth2 does not issue an auth receipt on insufficient methods")

	issued, err := f.service.AuthenticateOAuth2WithReceipt(credential.ID, secret, challenge.Receipt.ID)

	require.NoError(t, err)
	assert.Equal(t, 3600, issued.ExpiresIn)
	assert.Equal(t, expires, issued.Token.ExpiresAt)
	assert.ElementsMatch(t, []string{"password", "application_credential"}, issued.Token.Methods)
	require.NotNil(t, issued.Token.ApplicationCredential)
	assert.Equal(t, credential.ID, issued.Token.ApplicationCredential.ID)
	assert.Equal(t, credential.Roles, issued.Token.Roles)
	assert.Equal(t, before+2, *f.generated, "only the successful token is allocated")

	before = *f.generated
	failed, err := f.service.AuthenticateOAuth2WithReceipt(credential.ID, secret, "invalid-receipt")
	var authentication app.AuthenticationError
	require.ErrorAs(t, err, &authentication)
	assert.Equal(t, "Could not find auth receipt: invalid-receipt.", authentication.Message)
	assert.Empty(t, failed.Token.ID)
	assert.Equal(t, before, *f.generated)
	_, err = f.service.AuthenticateOAuth2WithReceipt(credential.ID, "wrong-secret", "invalid-receipt")
	require.ErrorAs(t, err, &authentication)
	assert.Equal(t, "The request you have made requires authentication.", authentication.Message,
		"credential proof failure precedes receipt validation")

	otherReceipt, err := f.service.IssueAuthReceipt(app.AdminUserID, []string{"password"})
	require.NoError(t, err)
	before = *f.generated
	_, err = f.service.AuthenticateOAuth2WithReceipt(credential.ID, secret, otherReceipt.Receipt.ID)
	require.ErrorAs(t, err, &authentication)
	assert.Equal(t, "Could not find auth receipt: "+otherReceipt.Receipt.ID+".", authentication.Message)
	assert.Equal(t, before, *f.generated)
}

type oauth2ContextCredential struct {
	credential domain.ApplicationCredential
	secret     string
	userID     string
	domainID   string
	projectID  string
}

func (s *grantSuite) oauth2ContextCredential(name string) oauth2ContextCredential {
	ownerDomain := s.createDomain("oauth2-owner-" + name)
	project := s.createProject("oauth2-project-"+name, app.DefaultDomainID)
	user := s.createUser("oauth2-user-"+name, ownerDomain)
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		ProjectID: project, UserID: user, RoleID: app.MemberRoleID,
	}))
	proof, err := s.authenticate(user, domain.Scope{Project: domain.Selector{ID: project}})
	s.Require().NoError(err)
	credential, secret, err := s.service.CreateApplicationCredential(proof.ID, user,
		domain.ApplicationCredentialRequest{Name: "oauth2-context-" + name})
	s.Require().NoError(err)
	return oauth2ContextCredential{
		credential: credential, secret: secret, userID: user, domainID: ownerDomain, projectID: project,
	}
}

func (s *grantSuite) oauth2AuthenticationMessage(err error, expected string) {
	var authentication app.AuthenticationError
	s.Require().ErrorAs(err, &authentication)
	s.Equal(expected, authentication.Message)
	s.ErrorIs(err, app.ErrInvalidCredentials)
}

func (s *grantSuite) TestOAuth2DisabledOwnerAndOwnerDomainPrecedeSecretValidation() {
	disabledUser := s.oauth2ContextCredential("disabled-user")
	owner, found := s.resources.GetUser(disabledUser.userID)
	s.Require().True(found)
	owner.Enabled = false
	// Update stored state directly so this test isolates authentication precedence
	// without the user-management route deleting application credentials first.
	s.Require().True(s.resources.UpdateUser(owner))
	_, err := s.service.AuthenticateOAuth2(disabledUser.credential.ID, "wrong-secret")
	s.oauth2AuthenticationMessage(err, "The request you have made requires authentication.")

	disabledDomain := s.oauth2ContextCredential("disabled-domain")
	namespace, found := s.resources.GetDomain(disabledDomain.domainID)
	s.Require().True(found)
	namespace.Enabled = false
	s.Require().True(s.resources.UpdateDomain(namespace))
	_, err = s.service.AuthenticateOAuth2(disabledDomain.credential.ID, "wrong-secret")
	s.oauth2AuthenticationMessage(err, "The request you have made requires authentication.")
}

func (s *grantSuite) TestOAuth2SecretValidationPrecedesProjectContextAndMissingProjectIsNotFound() {
	disabledProject := s.oauth2ContextCredential("disabled-project")
	project, found := s.resources.GetProject(disabledProject.projectID)
	s.Require().True(found)
	project.Enabled = false
	s.Require().True(s.resources.UpdateProject(project))
	_, ordinaryErr := s.service.AuthenticateApplicationCredential(domain.ApplicationCredentialAuth{
		ID: disabledProject.credential.ID, Secret: "wrong-secret",
	})
	s.Equal(app.ErrInvalidCredentials, ordinaryErr)
	var contextual app.AuthenticationError
	s.False(errors.As(ordinaryErr, &contextual))
	_, err := s.service.AuthenticateOAuth2(disabledProject.credential.ID, "wrong-secret")
	s.oauth2AuthenticationMessage(err, "The request you have made requires authentication.")
	_, err = s.service.AuthenticateOAuth2(disabledProject.credential.ID, disabledProject.secret)
	s.Equal(app.SubjectTokenError{
		Message: "Unable to validate token because project " + disabledProject.projectID + " is disabled",
	}, err)

	missingProject := s.oauth2ContextCredential("missing-project")
	// Retain the credential to isolate missing-project authentication context.
	s.Require().True(s.resources.DeleteProject(missingProject.projectID))
	_, err = s.service.AuthenticateOAuth2(missingProject.credential.ID, missingProject.secret)
	s.Equal(app.SubjectTokenError{
		Message: "Could not find project: " + missingProject.projectID + ".",
	}, err)
}

// Default SecurityError rendering hides custom no-access explanations.
func (s *grantSuite) TestOAuth2CurrentRoleIntersectionFailureUsesDefaultUnauthorized() {
	client := s.oauth2ContextCredential("no-roles")
	// Keep the stored proof while changing its effective-role snapshot; this
	// isolates authentication from assignment-management cleanup notifications.
	s.Require().True(s.resources.RemoveAssignment(domain.Assignment{
		RoleID: app.MemberRoleID, ActorKind: domain.ActorUser, ActorID: client.userID,
		TargetKind: domain.TargetProject, TargetID: client.projectID,
	}))
	_, ordinaryErr := s.service.AuthenticateApplicationCredential(domain.ApplicationCredentialAuth{
		ID: client.credential.ID, Secret: client.secret,
	})
	s.Equal(app.ErrNoProjectAccess, ordinaryErr)
	_, err := s.service.AuthenticateOAuth2(client.credential.ID, client.secret)
	s.oauth2AuthenticationMessage(err, "The request you have made requires authentication.")
}
