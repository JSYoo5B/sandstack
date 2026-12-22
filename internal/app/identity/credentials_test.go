package identity_test

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

const credentialUserPassword = "credential-user-password"

type credentialSuite struct {
	suite.Suite
	service  *app.Service
	fixture  domain.Fixture
	admin    string
	owner    string
	other    string
	otherID  string
	sequence int
}

func TestCredentials(t *testing.T) {
	suite.Run(t, new(credentialSuite))
}

func (s *credentialSuite) SetupTest() {
	fixture, login := testIdentity()
	s.fixture = fixture
	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	service, err := app.New(app.Bootstrap{Fixture: fixture, FixturePassword: login.Password},
		time.Hour, func() time.Time { return now }, func() string { return "entropy" },
		store.NewResources(), store.New(), store.NewApplicationCredentials(), bytes.NewReader(sequentialBytes(4096)))
	s.Require().NoError(err)
	s.sequence = 0
	s.service = service.WithResourceIDs(func() string {
		s.sequence++
		return fmt.Sprintf("generated-%02d", s.sequence)
	}).WithCredentials(store.NewCredentials(), idSequence("ec2-access", "ec2-secret", "ec2-access-2", "ec2-secret-2"))
	admin, err := s.service.IssueAdminToken(false)
	s.Require().NoError(err)
	s.admin = admin.ID
	owner, err := s.service.Authenticate(login)
	s.Require().NoError(err)
	s.owner = owner.ID
	created, err := s.service.CreateUser(s.admin, map[string]any{"user": map[string]any{
		"name": "other", "domain_id": app.DefaultDomainID, "password": credentialUserPassword,
	}})
	s.Require().NoError(err)
	s.otherID = created.ID
	s.Require().NoError(s.service.CreateProjectUserGrant(s.admin, app.ProjectUserGrant{
		ProjectID: fixture.Project.ID, UserID: s.otherID, RoleID: app.MemberRoleID,
	}))
	other, err := s.service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: s.otherID}, Password: credentialUserPassword,
		Scope: domain.Scope{Project: domain.Selector{ID: fixture.Project.ID}},
	})
	s.Require().NoError(err)
	s.other = other.ID
}

func credentialRequest(fields map[string]any) map[string]any {
	return map[string]any{"credential": fields}
}

func (s *credentialSuite) create(token string, fields map[string]any) domain.CredentialRecord {
	created, err := s.service.CreateCredential(token, credentialRequest(fields))
	s.Require().NoError(err)
	return created
}

func (s *credentialSuite) TestCreateStoresGenericAndEC2Credentials() {
	cert := s.create(s.owner, map[string]any{
		"user_id": s.fixture.User.ID, "type": "cert", "blob": "certificate", "id": "ignored", "x-tag": "kept",
	})
	ec2 := s.create(s.owner, map[string]any{
		"user_id": s.fixture.User.ID, "project_id": s.fixture.Project.ID, "type": "ec2",
		"blob": `{"access":"key","secret":"sécret","trust_id":"forged","app_cred_id":"forged","extra":[1,true]}`,
	})

	ec2View, ec2Err := s.service.GetEC2Credential(s.owner, s.fixture.User.ID, "key")

	s.Equal(domain.CredentialRecord{
		ID: "generated-02", UserID: s.fixture.User.ID, Type: "cert", Blob: "certificate",
		Extra: domain.Attributes{"x_tag": "kept"},
	}, cert)
	s.Equal(domain.EC2CredentialID("key"), ec2.ID)
	s.Equal(`{"access": "key", "secret": "s\u00e9cret", "extra": [1, true]}`, ec2.Blob)
	s.Require().NoError(ec2Err)
	s.Equal(domain.EC2Credential{
		Access: "key", Secret: "sécret", UserID: s.fixture.User.ID, ProjectID: s.fixture.Project.ID,
	}, ec2View)
}

func (s *credentialSuite) TestCreateRejectsInvalidRequests() {
	tests := map[string]struct {
		token  string
		fields map[string]any
		err    error
	}{
		"another user": {s.owner, map[string]any{"user_id": s.otherID, "type": "cert", "blob": "x"},
			app.ForbiddenActionError{Action: "identity:create_credential"}},
		"invalid ec2 blob": {s.owner, map[string]any{"user_id": s.fixture.User.ID, "type": "ec2", "blob": "{"},
			app.ValidationError{Message: "Invalid blob in credential"}},
		"empty ec2 blob": {s.owner, map[string]any{"user_id": s.fixture.User.ID, "type": "EC2", "blob": "{}"},
			app.ValidationError{Message: "Expecting to find blob in credential. The server could not comply with " +
				"the request since it is either malformed or otherwise incorrect. The client is assumed to be in error."}},
		"ec2 blob without access": {s.owner, map[string]any{
			"user_id": s.fixture.User.ID, "type": "ec2", "blob": `{"access":null}`,
		}, app.ValidationError{Message: "Expecting to find access in credential. The server could not comply with " +
			"the request since it is either malformed or otherwise incorrect. The client is assumed to be in error."}},
		"numeric access": {s.owner, map[string]any{"user_id": s.fixture.User.ID, "type": "ec2", "blob": `{"access":1}`},
			app.ErrUnexpected},
	}
	for name, test := range tests {
		s.Run(name, func() {
			_, err := s.service.CreateCredential(test.token, credentialRequest(test.fields))

			s.Equal(test.err, err)
		})
	}
	duplicate := map[string]any{"user_id": s.fixture.User.ID, "type": "ec2", "blob": `{"access":"same"}`}
	s.create(s.owner, duplicate)

	_, err := s.service.CreateCredential(s.owner, credentialRequest(duplicate))

	s.Equal(app.ConflictError{Kind: "credential", Details: "Duplicate entry found with ID " +
		domain.EC2CredentialID("same")}, err)
}

func (s *credentialSuite) TestReadsFollowOwnershipAndPolicy() {
	own := s.create(s.owner, map[string]any{"user_id": s.fixture.User.ID, "type": "cert", "blob": "own"})
	others := s.create(s.other, map[string]any{"user_id": s.otherID, "type": "totp", "blob": "other"})

	ownerList, _, ownerErr := s.service.ListCredentials(s.owner, domain.CredentialFilter{}, "")
	adminList, _, adminErr := s.service.ListCredentials(s.admin, domain.CredentialFilter{}, "")
	filtered, _, filteredErr := s.service.ListCredentials(s.admin, domain.CredentialFilter{Types: []string{"totp"}}, "")
	_, foreignErr := s.service.GetCredential(s.owner, others.ID)
	_, missingErr := s.service.GetCredential(s.owner, "missing")
	_, adminMissingErr := s.service.GetCredential(s.admin, "missing")
	adminRead, adminReadErr := s.service.GetCredential(s.admin, others.ID)

	s.Require().NoError(ownerErr)
	s.Equal([]domain.CredentialRecord{own}, ownerList)
	s.Require().NoError(adminErr)
	s.Equal([]domain.CredentialRecord{own, others}, adminList)
	s.Require().NoError(filteredErr)
	s.Equal([]domain.CredentialRecord{others}, filtered)
	s.Equal(app.ForbiddenActionError{Action: "identity:get_credential"}, foreignErr)
	s.Equal(app.ForbiddenActionError{Action: "identity:get_credential"}, missingErr)
	s.Equal(app.NotFoundError{Kind: "credential", ID: "missing"}, adminMissingErr)
	s.Require().NoError(adminReadErr)
	s.Equal(others, adminRead)
}

func (s *credentialSuite) TestUpdateReplacesBlobAndProtectsEC2Scope() {
	cert := s.create(s.owner, map[string]any{"user_id": s.fixture.User.ID, "type": "cert", "blob": "old"})
	ec2 := s.create(s.owner, map[string]any{
		"user_id": s.fixture.User.ID, "project_id": s.fixture.Project.ID, "type": "ec2", "blob": `{"access":"key"}`,
	})

	updated, updateErr := s.service.UpdateCredential(s.owner, cert.ID, credentialRequest(map[string]any{"blob": "new"}))
	_, scopeErr := s.service.UpdateCredential(s.owner, ec2.ID, credentialRequest(map[string]any{
		"blob": `{"access":"key","trust_id":"t"}`,
	}))
	_, invalidErr := s.service.UpdateCredential(s.owner, ec2.ID, credentialRequest(map[string]any{"blob": "[]"}))
	rekeyed, rekeyErr := s.service.UpdateCredential(s.owner, ec2.ID, credentialRequest(map[string]any{
		"blob": `{"access":"rotated","secret":"next"}`,
	}))
	_, foreignErr := s.service.UpdateCredential(s.other, cert.ID, credentialRequest(map[string]any{"blob": "x"}))

	s.Require().NoError(updateErr)
	s.Equal("new", updated.Blob)
	s.Equal(app.ValidationError{Message: "trust_id can not be updated for credential"}, scopeErr)
	s.ErrorIs(invalidErr, app.ErrValidation)
	s.Require().NoError(rekeyErr)
	s.Equal(ec2.ID, rekeyed.ID)
	s.Equal(`{"access":"rotated","secret":"next"}`, rekeyed.Blob)
	s.Equal(app.ForbiddenActionError{Action: "identity:update_credential"}, foreignErr)
}

func (s *credentialSuite) TestDelegatedTokensCannotTouchCredentials() {
	own := s.create(s.owner, map[string]any{"user_id": s.fixture.User.ID, "type": "cert", "blob": "own"})
	unrestricted := true
	appCred, secret, err := s.service.CreateApplicationCredential(s.owner, s.fixture.User.ID,
		domain.ApplicationCredentialRequest{Name: "ci", Unrestricted: &unrestricted})
	s.Require().NoError(err)
	delegated, err := s.service.AuthenticateApplicationCredential(domain.ApplicationCredentialAuth{
		ID: appCred.ID, Secret: secret,
	})
	s.Require().NoError(err)

	listed, _, listErr := s.service.ListCredentials(delegated.ID, domain.CredentialFilter{}, "")
	_, getErr := s.service.GetCredential(delegated.ID, own.ID)
	_, createErr := s.service.CreateCredential(delegated.ID, credentialRequest(map[string]any{
		"user_id": s.fixture.User.ID, "type": "cert", "blob": "x",
	}))
	deleteErr := s.service.DeleteCredential(delegated.ID, own.ID)

	s.Require().NoError(listErr)
	s.Empty(listed)
	s.Equal(app.ErrDelegatedCredentialAccess, getErr)
	s.Equal(app.ErrDelegatedCredentialAccess, createErr)
	s.Equal(app.ErrDelegatedCredentialAccess, deleteErr)
}

func (s *credentialSuite) TestEC2RoutesServeAdministratorsAndRejectOtherTypes() {
	created, createErr := s.service.CreateEC2Credential(s.admin, s.otherID, &s.fixture.Project.ID)
	cert := s.create(s.owner, map[string]any{"user_id": s.fixture.User.ID, "type": "cert", "blob": "x"})

	listed, listErr := s.service.ListEC2Credentials(s.admin, s.otherID)
	_, missingUserErr := s.service.ListEC2Credentials(s.admin, "missing")
	_, otherTypeErr := s.service.GetCredential(s.owner, cert.ID)
	_, unknownErr := s.service.GetEC2Credential(s.admin, s.otherID, "unknown")
	ownerList, _, ownerListErr := s.service.ListCredentials(s.other, domain.CredentialFilter{Types: []string{"ec2"}}, "")

	s.Require().NoError(createErr)
	s.Equal(s.otherID, created.UserID)
	s.Require().NoError(listErr)
	s.Equal([]domain.EC2Credential{created}, listed)
	s.ErrorIs(missingUserErr, app.ErrUserNotFound)
	s.Require().NoError(otherTypeErr)
	s.ErrorIs(unknownErr, app.ErrEC2CredentialNotFound)
	s.Require().NoError(ownerListErr)
	s.Len(ownerList, 1)
	s.Equal(`{"access": "ec2-access", "secret": "ec2-secret", "trust_id": null}`, ownerList[0].Blob)
}

func (s *credentialSuite) TestEC2RouteRejectsCredentialsOfAnotherType() {
	stored := s.create(s.owner, map[string]any{"user_id": s.fixture.User.ID, "type": "EC2", "blob": `{"access":"upper"}`})

	_, err := s.service.GetEC2Credential(s.owner, s.fixture.User.ID, "upper")

	s.Equal(domain.EC2CredentialID("upper"), stored.ID)
	s.ErrorIs(err, app.ErrEC2AccessKeyNotFound)
}

func (s *credentialSuite) TestUserAndProjectDeletionRemoveCredentials() {
	s.create(s.other, map[string]any{"user_id": s.otherID, "type": "cert", "blob": "x"})
	kept := s.create(s.owner, map[string]any{"user_id": s.fixture.User.ID, "type": "cert", "blob": "kept"})

	s.Require().NoError(s.service.DeleteUser(s.admin, s.otherID))
	listed, _, err := s.service.ListCredentials(s.admin, domain.CredentialFilter{}, "")

	s.Require().NoError(err)
	s.Equal([]domain.CredentialRecord{kept}, listed)
}
