package identity_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

type ec2Fixture struct {
	service *app.Service
	primary domain.Fixture
	second  domain.Fixture
	token   domain.Token
}

func newEC2Fixture(t *testing.T, keys ...string) ec2Fixture {
	t.Helper()
	service, primary, credentials, second := newMultiFixtureService(t)
	service.WithEC2Credentials(store.NewEC2Credentials(), idSequence(keys...))
	token, err := service.Authenticate(credentials)
	require.NoError(t, err)
	return ec2Fixture{service: service, primary: primary, second: second, token: token}
}

func (f ec2Fixture) authenticate(t *testing.T, credentials domain.Credentials) domain.Token {
	t.Helper()
	token, err := f.service.Authenticate(credentials)
	require.NoError(t, err)
	return token
}

func (f ec2Fixture) secondToken(t *testing.T) domain.Token {
	t.Helper()
	return f.authenticate(t, domain.Credentials{
		User: domain.Selector{ID: f.second.User.ID}, Scope: projectScope(domain.Selector{ID: f.second.Project.ID}),
		Password: secondPassword,
	})
}

func projectID(id string) *string {
	return &id
}

// Keystone EC2 credential handlers and default policies.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L435-L548
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/ec2_credential.py#L48-L102
func TestCreateEC2CredentialUsesGeneratedKeysAndRequestedProject(t *testing.T) {
	f := newEC2Fixture(t, "access-one", "secret-one", "access-two", "secret-two")

	own, err := f.service.CreateEC2Credential(f.token.ID, f.primary.User.ID, projectID(f.primary.Project.ID))
	require.NoError(t, err)
	other, err := f.service.CreateEC2Credential(f.token.ID, f.primary.User.ID, projectID(f.second.Project.ID))
	require.NoError(t, err)

	assert.Equal(t, domain.EC2Credential{
		Access: "access-one", Secret: "secret-one", UserID: f.primary.User.ID, ProjectID: f.primary.Project.ID,
	}, own)
	assert.Equal(t, domain.EC2Credential{
		Access: "access-two", Secret: "secret-two", UserID: f.primary.User.ID, ProjectID: f.second.Project.ID,
	}, other)
	listed, err := f.service.ListEC2Credentials(f.token.ID, f.primary.User.ID)
	require.NoError(t, err)
	assert.Equal(t, []domain.EC2Credential{own, other}, listed)
	read, err := f.service.GetEC2Credential(f.token.ID, f.primary.User.ID, own.Access)
	require.NoError(t, err)
	assert.Equal(t, own, read)
}

func TestCreateEC2CredentialRejectsRequests(t *testing.T) {
	f := newEC2Fixture(t, "access", "secret")
	unscoped := f.authenticate(t, domain.Credentials{
		User: domain.Selector{ID: f.primary.User.ID}, Password: "password",
	})
	tests := map[string]struct {
		token     string
		userID    string
		projectID *string
		err       error
	}{
		"another user":       {f.token.ID, f.second.User.ID, projectID(f.primary.Project.ID), app.ErrForbidden},
		"unknown user":       {f.token.ID, "unknown-user", projectID(f.primary.Project.ID), app.ErrForbidden},
		"unscoped token":     {unscoped.ID, f.primary.User.ID, projectID(f.primary.Project.ID), app.ErrForbidden},
		"unknown project":    {f.token.ID, f.primary.User.ID, projectID("unknown-project"), app.ErrProjectNotFound},
		"missing project":    {f.token.ID, f.primary.User.ID, nil, app.ErrProjectNotFound},
		"project name":       {f.token.ID, f.primary.User.ID, projectID(f.primary.Project.Name), app.ErrProjectNotFound},
		"invalid token":      {"invalid", f.primary.User.ID, projectID(f.primary.Project.ID), app.ErrInvalidToken},
		"unknown and denied": {f.token.ID, f.second.User.ID, projectID("unknown-project"), app.ErrForbidden},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := f.service.CreateEC2Credential(test.token, test.userID, test.projectID)

			assert.ErrorIs(t, err, test.err)
		})
	}
	listed, err := f.service.ListEC2Credentials(f.token.ID, f.primary.User.ID)
	require.NoError(t, err)
	assert.Empty(t, listed)
}

func TestCreateEC2CredentialRejectsUnusableGeneratedKeys(t *testing.T) {
	tests := map[string][]string{
		"no keys":       {},
		"empty secret":  {"access", ""},
		"same values":   {"value", "value"},
		"reused access": {"access", "secret", "access", "other-secret"},
	}
	for name, keys := range tests {
		t.Run(name, func(t *testing.T) {
			f := newEC2Fixture(t, keys...)
			if name == "reused access" {
				_, err := f.service.CreateEC2Credential(f.token.ID, f.primary.User.ID, projectID(f.primary.Project.ID))
				require.NoError(t, err)
			}

			_, err := f.service.CreateEC2Credential(f.token.ID, f.primary.User.ID, projectID(f.primary.Project.ID))

			assert.ErrorIs(t, err, app.ErrEC2CredentialGeneration)
		})
	}
}

func TestEC2CredentialsRequireConfiguredStore(t *testing.T) {
	service, primary, credentials, _ := newMultiFixtureService(t)
	token, err := service.Authenticate(credentials)
	require.NoError(t, err)

	_, createErr := service.CreateEC2Credential(token.ID, primary.User.ID, projectID(primary.Project.ID))
	_, listErr := service.ListEC2Credentials(token.ID, primary.User.ID)
	_, getErr := service.GetEC2Credential(token.ID, primary.User.ID, "access")
	deleteErr := service.DeleteEC2Credential(token.ID, primary.User.ID, "access")

	assert.ErrorIs(t, createErr, app.ErrEC2CredentialsUnavailable)
	assert.ErrorIs(t, listErr, app.ErrEC2CredentialsUnavailable)
	assert.ErrorIs(t, getErr, app.ErrEC2CredentialsUnavailable)
	assert.ErrorIs(t, deleteErr, app.ErrEC2CredentialsUnavailable)
}

func TestEC2CredentialOwnershipFollowsStoredCredential(t *testing.T) {
	f := newEC2Fixture(t, "access", "secret")
	created, err := f.service.CreateEC2Credential(f.token.ID, f.primary.User.ID, projectID(f.primary.Project.ID))
	require.NoError(t, err)
	second := f.secondToken(t)
	unscoped := f.authenticate(t, domain.Credentials{
		User: domain.Selector{ID: f.primary.User.ID}, Password: "password",
	})

	_, secondListErr := f.service.ListEC2Credentials(second.ID, f.primary.User.ID)
	_, secondGetErr := f.service.GetEC2Credential(second.ID, f.second.User.ID, created.Access)
	secondDeleteErr := f.service.DeleteEC2Credential(second.ID, f.second.User.ID, created.Access)
	_, missingErr := f.service.GetEC2Credential(f.token.ID, f.primary.User.ID, "missing")
	_, unknownUserErr := f.service.GetEC2Credential(f.token.ID, "unknown-user", created.Access)
	viaOtherPath, otherPathErr := f.service.GetEC2Credential(f.token.ID, f.second.User.ID, created.Access)
	unscopedList, unscopedListErr := f.service.ListEC2Credentials(unscoped.ID, f.primary.User.ID)
	unscopedRead, unscopedGetErr := f.service.GetEC2Credential(unscoped.ID, f.primary.User.ID, created.Access)
	unscopedDeleteErr := f.service.DeleteEC2Credential(unscoped.ID, f.primary.User.ID, created.Access)

	assert.ErrorIs(t, secondListErr, app.ErrForbidden)
	assert.ErrorIs(t, secondGetErr, app.ErrForbidden)
	assert.ErrorIs(t, secondDeleteErr, app.ErrForbidden)
	assert.ErrorIs(t, missingErr, app.ErrEC2CredentialNotFound)
	assert.ErrorIs(t, unknownUserErr, app.ErrUserNotFound)
	require.NoError(t, otherPathErr)
	assert.Equal(t, created, viaOtherPath)
	require.NoError(t, unscopedListErr)
	assert.Equal(t, []domain.EC2Credential{created}, unscopedList)
	require.NoError(t, unscopedGetErr)
	assert.Equal(t, created, unscopedRead)
	assert.ErrorIs(t, unscopedDeleteErr, app.ErrForbidden)

	require.NoError(t, f.service.DeleteEC2Credential(f.token.ID, f.primary.User.ID, created.Access))

	_, err = f.service.GetEC2Credential(f.token.ID, f.primary.User.ID, created.Access)
	assert.ErrorIs(t, err, app.ErrEC2CredentialNotFound)
	err = f.service.DeleteEC2Credential(f.token.ID, f.primary.User.ID, created.Access)
	assert.ErrorIs(t, err, app.ErrEC2CredentialNotFound)
}

func TestEC2CredentialsRejectApplicationCredentialTokens(t *testing.T) {
	f := newEC2Fixture(t, "access", "secret", "next-access", "next-secret")
	created, err := f.service.CreateEC2Credential(f.token.ID, f.primary.User.ID, projectID(f.primary.Project.ID))
	require.NoError(t, err)
	unrestricted := true
	applicationCredential, secret, err := f.service.CreateApplicationCredential(
		f.token.ID, f.primary.User.ID,
		domain.ApplicationCredentialRequest{Name: "ci", Unrestricted: &unrestricted},
	)
	require.NoError(t, err)
	delegated, err := f.service.AuthenticateApplicationCredential(domain.ApplicationCredentialAuth{
		ID: applicationCredential.ID, Secret: secret,
	})
	require.NoError(t, err)

	_, createErr := f.service.CreateEC2Credential(delegated.ID, f.primary.User.ID, projectID(f.primary.Project.ID))
	_, missingProjectErr := f.service.CreateEC2Credential(delegated.ID, f.primary.User.ID, projectID("missing"))
	_, listErr := f.service.ListEC2Credentials(delegated.ID, f.primary.User.ID)
	_, getErr := f.service.GetEC2Credential(delegated.ID, f.primary.User.ID, created.Access)
	deleteErr := f.service.DeleteEC2Credential(delegated.ID, f.primary.User.ID, created.Access)

	assert.ErrorIs(t, createErr, app.ErrDelegatedCredentialAccess)
	assert.ErrorIs(t, missingProjectErr, app.ErrProjectNotFound)
	assert.ErrorIs(t, listErr, app.ErrDelegatedCredentialAccess)
	assert.ErrorIs(t, getErr, app.ErrDelegatedCredentialAccess)
	assert.ErrorIs(t, deleteErr, app.ErrDelegatedCredentialAccess)
	listed, err := f.service.ListEC2Credentials(f.token.ID, f.primary.User.ID)
	require.NoError(t, err)
	assert.Equal(t, []domain.EC2Credential{created}, listed)
}

// Keystone deletes a user's credentials with the user and a project's
// credentials with the project.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/core.py#L1407-L1424
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/core.py#L524-L537
func TestDeletingUserAndProjectRemovesTheirEC2Credentials(t *testing.T) {
	f := newEC2Fixture(t, "control-access", "control-secret", "primary-own", "primary-own-secret",
		"primary-control", "primary-control-secret")
	created := createIdentity(t, f.service, "control-user", controlPassword, "control-project",
		f.primary.User.Domain, f.primary.Project.Domain, "control-project-id", "control-user-id")
	controlToken := f.authenticate(t, domain.Credentials{
		User: domain.Selector{ID: created.User.ID}, Scope: projectScope(domain.Selector{ID: created.Project.ID}),
		Password: controlPassword,
	})
	_, err := f.service.CreateEC2Credential(controlToken.ID, created.User.ID, projectID(created.Project.ID))
	require.NoError(t, err)
	kept, err := f.service.CreateEC2Credential(f.token.ID, f.primary.User.ID, projectID(f.primary.Project.ID))
	require.NoError(t, err)
	_, err = f.service.CreateEC2Credential(f.token.ID, f.primary.User.ID, projectID(created.Project.ID))
	require.NoError(t, err)

	admin, err := f.service.IssueAdminToken(false)
	require.NoError(t, err)
	require.NoError(t, f.service.DeleteUser(admin.ID, created.User.ID))
	require.NoError(t, f.service.DeleteProject(admin.ID, created.Project.ID))

	listed, err := f.service.ListEC2Credentials(f.token.ID, f.primary.User.ID)
	require.NoError(t, err)
	assert.Equal(t, []domain.EC2Credential{kept}, listed)
	_, err = f.service.GetEC2Credential(f.token.ID, f.primary.User.ID, "control-access")
	assert.ErrorIs(t, err, app.ErrEC2CredentialNotFound)
}

func TestResetRemovesEC2Credentials(t *testing.T) {
	f := newEC2Fixture(t, "access", "secret")
	_, err := f.service.CreateEC2Credential(f.token.ID, f.primary.User.ID, projectID(f.primary.Project.ID))
	require.NoError(t, err)

	f.service.Reset()

	token := f.authenticate(t, domain.Credentials{
		User: domain.Selector{ID: f.primary.User.ID}, Scope: projectScope(domain.Selector{ID: f.primary.Project.ID}),
		Password: "password",
	})
	listed, err := f.service.ListEC2Credentials(token.ID, f.primary.User.ID)
	require.NoError(t, err)
	assert.Empty(t, listed)
}
