package identity_test

import (
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"testing"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
	"github.com/stretchr/testify/suite"
)

type oauth1Suite struct {
	suite.Suite
	service   *app.Service
	resources *store.Resources
	admin     string
	fixture   domain.Fixture
	now       time.Time
}

func TestOAuth1(t *testing.T) { suite.Run(t, new(oauth1Suite)) }

func (s *oauth1Suite) SetupTest() {
	fixture, credentials := testIdentity()
	s.fixture = fixture
	s.now = time.Date(2030, time.January, 2, 3, 4, 5, 123456000, time.UTC)
	s.resources = store.NewResources()
	service, err := app.New(app.Bootstrap{
		AdminPassword: bootstrapAdminPassword, Fixture: fixture, FixturePassword: credentials.Password,
	}, time.Hour, func() time.Time { return s.now }, func() string { return "entropy" },
		s.resources, store.New(), store.NewApplicationCredentials(), rand.New(rand.NewSource(17)))
	s.Require().NoError(err)
	sequence := 0
	s.service = service.WithResourceIDs(func() string { sequence++; return fmt.Sprintf("oauth-resource-%d", sequence) })
	s.refreshAdmin()
}

func (s *oauth1Suite) refreshAdmin() {
	token, err := s.service.IssueAdminToken(false)
	s.Require().NoError(err)
	s.admin = token.ID
}

func (s *oauth1Suite) consumer() domain.Consumer {
	consumer, err := s.service.CreateConsumer(s.admin, map[string]any{}, nil)
	s.Require().NoError(err)
	return consumer
}

func (s *oauth1Suite) proof(consumer domain.Consumer, tokenID, tokenSecret, verifier string) app.OAuth1Proof {
	return app.OAuth1Proof{
		ConsumerID: consumer.ID, TokenID: tokenID, Verifier: verifier,
		Verify: func(clientSecret, secret string, now time.Time) error {
			s.Equal(consumer.Secret, clientSecret)
			s.Equal(tokenSecret, secret)
			s.Equal(s.now, now)
			return nil
		},
	}
}

// Keystone SecurityError._build_message suppresses supplied Unauthorized
// diagnostics with its default insecure_debug=False configuration.
func (s *oauth1Suite) TestProofErrorsUseSecureDefaultRendering() {
	consumer := s.consumer()
	for _, verifier := range []func(string, string, time.Time) error{
		nil,
		func(string, string, time.Time) error {
			return app.AuthenticationError{Message: "private verifier diagnostic"}
		},
	} {
		proof := app.OAuth1Proof{ConsumerID: consumer.ID, Verify: verifier}

		_, err := s.service.CreateOAuth1RequestToken(app.AdminProjectID, proof)

		s.EqualError(err, "The request you have made requires authentication.")
		var authentication app.AuthenticationError
		s.ErrorAs(err, &authentication)
	}
	access := s.access(consumer, []app.OAuth1Role{{ID: app.AdminRoleID}})
	proof := app.OAuth1Proof{ConsumerID: consumer.ID, TokenID: access.ID,
		Verify: func(string, string, time.Time) error {
			return errors.Join(app.ErrOAuth1MalformedProof,
				app.AuthenticationError{Message: "private protected-resource diagnostic"})
		},
	}

	_, err := s.service.AuthenticateOAuth1(proof, domain.Scope{})

	s.ErrorIs(err, app.ErrOAuth1MalformedProof)
	var authentication app.AuthenticationError
	s.Require().ErrorAs(err, &authentication)
	s.Equal("The request you have made requires authentication.", authentication.Message)
	s.NotContains(err.Error(), "private protected-resource diagnostic")
}

func (s *oauth1Suite) request(consumer domain.Consumer) domain.OAuth1RequestToken {
	request, err := s.service.CreateOAuth1RequestToken(app.AdminProjectID, s.proof(consumer, "", "", ""))
	s.Require().NoError(err)
	return request
}

func (s *oauth1Suite) access(consumer domain.Consumer, roles []app.OAuth1Role) domain.OAuth1AccessToken {
	request := s.request(consumer)
	verifier, err := s.service.AuthorizeOAuth1RequestToken(s.admin, request.ID, roles, nil)
	s.Require().NoError(err)
	access, err := s.service.CreateOAuth1AccessToken(s.proof(consumer, request.ID, request.Secret, verifier))
	s.Require().NoError(err)
	return access
}

func (s *oauth1Suite) TestLifecycleRedactionRoleViewsAndBackingTokenInvalidation() {
	consumer := s.consumer()
	request := s.request(consumer)
	s.Equal(s.now.Add(8*time.Hour), request.ExpiresAt)
	verifier, err := s.service.AuthorizeOAuth1RequestToken(s.admin, request.ID, []app.OAuth1Role{
		{Name: "admin"}, {ID: app.AdminRoleID},
	}, nil)
	s.Require().NoError(err)
	s.Len(verifier, 8)
	unique := map[rune]bool{}
	for _, character := range verifier {
		unique[character] = true
	}
	s.Len(unique, 8)
	s.Regexp(`^[abcdefghkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789]{8}$`, verifier)
	access, err := s.service.CreateOAuth1AccessToken(s.proof(consumer, request.ID, request.Secret, verifier))
	s.Require().NoError(err)
	s.Equal(s.now.Add(24*time.Hour), access.ExpiresAt)
	s.Equal(app.AdminUserID, access.UserID)
	s.Equal(app.AdminProjectID, access.ProjectID)
	s.Equal([]string{app.AdminRoleID}, access.RoleIDs)
	_, found := s.resources.GetOAuth1RequestToken(request.ID)
	s.False(found)
	called := false
	_, err = s.service.CreateOAuth1AccessToken(app.OAuth1Proof{
		ConsumerID: consumer.ID, TokenID: request.ID, Verifier: verifier,
		Verify: func(string, string, time.Time) error { called = true; return nil },
	})
	s.EqualError(err, "Request token not found")
	s.False(called)
	view, err := s.service.GetOAuth1AccessToken(s.admin, app.AdminUserID, access.ID)
	s.Require().NoError(err)
	s.Empty(view.Secret)
	roles, err := s.service.ListOAuth1AccessTokenRoles(s.admin, app.AdminUserID, access.ID)
	s.Require().NoError(err)
	s.Require().Len(roles, 1)
	s.Equal(app.AdminRoleID, roles[0].ID)
	_, err = s.service.GetOAuth1AccessTokenRole(s.admin, app.AdminUserID, access.ID, app.MemberRoleID)
	s.ErrorIs(err, app.ErrNotFound)
	issued, err := s.service.AuthenticateOAuth1(s.proof(consumer, access.ID, access.Secret, ""), domain.Scope{
		Project: domain.Selector{ID: s.fixture.Project.ID},
	})
	s.Require().NoError(err)
	s.Equal(app.AdminProjectID, issued.Project.ID)
	s.Equal([]string{"oauth1"}, issued.Methods)
	s.Equal(&domain.OAuth1Token{ConsumerID: consumer.ID, AccessTokenID: access.ID}, issued.OAuth1)
	s.Len(issued.Roles, 4)
	_, err = s.service.AuthenticateToken(domain.TokenAuth{ID: issued.ID})
	s.ErrorIs(err, app.ErrForbidden)
	s.Contains(err.Error(), "Using OAuth-scoped token to create another token")
	_, err = s.service.GetOAuth1AccessToken(issued.ID, app.AdminUserID, access.ID)
	s.EqualError(err, "You are not authorized to perform the requested action.")
	// Unlike CRUD, role subresources have no explicit delegated-token guard.
	_, err = s.service.ListOAuth1AccessTokenRoles(issued.ID, app.AdminUserID, access.ID)
	s.Require().NoError(err)
	another := s.consumer()
	accepted, err := s.service.AuthenticateOAuth1(s.proof(another, access.ID, access.Secret, ""), domain.Scope{})
	s.Require().NoError(err)
	s.Equal(consumer.ID, accepted.OAuth1.ConsumerID)
	s.Require().NoError(s.service.DeleteOAuth1AccessToken(s.admin, app.AdminUserID, access.ID))
	s.ErrorIs(s.service.Validate(issued.ID), app.ErrInvalidToken)
	s.ErrorIs(s.service.Validate(accepted.ID), app.ErrInvalidToken)
}

func (s *oauth1Suite) TestAuthorizedRolesIntersectCurrentAssignmentsAndExpandImplications() {
	consumer := s.consumer()
	parent, err := s.service.CreateRole(s.admin, map[string]any{"role": map[string]any{"name": "delegated"}})
	s.Require().NoError(err)
	child, err := s.service.CreateRole(s.admin, map[string]any{"role": map[string]any{"name": "child"}})
	s.Require().NoError(err)
	grant := app.Grant{ProjectID: app.AdminProjectID, UserID: app.AdminUserID, RoleID: parent.ID}
	s.Require().NoError(s.service.CreateGrant(s.admin, grant))
	access := s.access(consumer, []app.OAuth1Role{{ID: parent.ID}})
	token, err := s.service.AuthenticateOAuth1(s.proof(consumer, access.ID, access.Secret, ""), domain.Scope{})
	s.Require().NoError(err)
	s.Equal([]domain.Role{{ID: parent.ID, Name: "delegated"}}, token.Roles)
	_, err = s.service.CreateImpliedRole(s.admin, parent.ID, child.ID)
	s.Require().NoError(err)
	current, err := getToken(s.service, s.admin, token.ID, false)
	s.Require().NoError(err)
	s.ElementsMatch([]domain.Role{{ID: parent.ID, Name: "delegated"}, {ID: child.ID, Name: "child"}}, current.Roles)
	storedRoles, err := s.service.ListOAuth1AccessTokenRoles(s.admin, app.AdminUserID, access.ID)
	s.Require().NoError(err)
	s.Require().Len(storedRoles, 1)
	s.Equal(parent.ID, storedRoles[0].ID)
	s.Require().NoError(s.service.RevokeGrant(s.admin, grant))
	s.ErrorIs(s.service.Validate(token.ID), app.ErrInvalidToken)
	_, err = s.service.AuthenticateOAuth1(s.proof(consumer, access.ID, access.Secret, ""), domain.Scope{})
	s.EqualError(err, app.ErrInvalidCredentials.Error())
}

func (s *oauth1Suite) TestExpirationEqualityAndExistingIdentityTokenLifetime() {
	consumer := s.consumer()
	request := s.request(consumer)
	s.now = request.ExpiresAt
	s.refreshAdmin()
	verifier, err := s.service.AuthorizeOAuth1RequestToken(
		s.admin, request.ID, []app.OAuth1Role{{ID: app.AdminRoleID}}, nil,
	)
	s.Require().NoError(err)
	access, err := s.service.CreateOAuth1AccessToken(s.proof(consumer, request.ID, request.Secret, verifier))
	s.Require().NoError(err)
	s.now = access.ExpiresAt
	issued, err := s.service.AuthenticateOAuth1(s.proof(consumer, access.ID, access.Secret, ""), domain.Scope{})
	s.Require().NoError(err)
	s.True(issued.ExpiresAt.After(access.ExpiresAt))
	s.now = s.now.Add(time.Microsecond)
	_, err = s.service.AuthenticateOAuth1(s.proof(consumer, access.ID, access.Secret, ""), domain.Scope{})
	s.EqualError(err, "The request you have made requires authentication.")
	s.Require().NoError(s.service.Validate(issued.ID))
	s.refreshAdmin()
	s.Require().NoError(s.service.DeleteConsumer(s.admin, consumer.ID))
	s.ErrorIs(s.service.Validate(issued.ID), app.ErrInvalidToken)
}

func (s *oauth1Suite) TestProofValidationAndOwnerFailurePrecedence() {
	consumer := s.consumer()
	request := s.request(consumer)
	proof := s.proof(consumer, request.ID, request.Secret, "unknown")
	protocol := app.ValidationError{Message: "protocol error precedes consumer binding"}
	proof.ConsumerID = "missing"
	proof.Verify = func(string, string, time.Time) error { return protocol }
	_, err := s.service.CreateOAuth1AccessToken(proof)
	s.ErrorIs(err, app.ErrValidation)
	s.EqualError(err, protocol.Error(), "ValidationError retains its own detailed formatter")
	proof.Verify = func(string, string, time.Time) error { return app.AuthenticationError{Message: "Invalid signature"} }
	_, err = s.service.CreateOAuth1AccessToken(proof)
	s.EqualError(err, "The request you have made requires authentication.")
	proof.ConsumerID = consumer.ID
	_, err = s.service.CreateOAuth1AccessToken(proof)
	s.EqualError(err, "The request you have made requires authentication.")
	access := s.access(consumer, []app.OAuth1Role{{ID: app.AdminRoleID}})
	_, err = s.service.GetOAuth1AccessToken(s.admin, "other", access.ID)
	s.EqualError(err, "Could not find: %(target)s.")
	_, err = s.service.ListOAuth1AccessTokenRoles(s.admin, "other", access.ID)
	s.EqualError(err, "Could not find: %(target)s.")
	_, err = s.service.GetOAuth1AccessTokenRole(s.admin, "other", access.ID, app.AdminRoleID)
	s.EqualError(err, "The request you have made requires authentication.")
	s.EqualError(s.service.DeleteOAuth1AccessToken(s.admin, "other", access.ID), "The request you have made requires authentication.")
	malformed := errors.Join(app.ErrOAuth1MalformedProof, app.AuthenticationError{
		Message: "Could not validate the access token",
	})
	protected := app.OAuth1Proof{ConsumerID: "missing", TokenID: access.ID,
		Verify: func(string, string, time.Time) error { return malformed },
	}
	_, err = s.service.AuthenticateOAuth1(protected, domain.Scope{})
	s.ErrorIs(err, app.ErrOAuth1MalformedProof)
	protected.Verify = func(string, string, time.Time) error { return app.AuthenticationError{Message: "wrong signature"} }
	_, err = s.service.AuthenticateOAuth1(protected, domain.Scope{})
	s.ErrorIs(err, app.ErrUnexpected)
	_, err = s.service.AuthenticateOAuth1(app.OAuth1Proof{ReadError: app.ErrUnexpected}, domain.Scope{
		Project: domain.Selector{ID: "missing"},
	})
	s.ErrorIs(err, app.ErrInvalidCredentials)
	s.NotErrorIs(err, app.ErrUnexpected)
}

func (s *oauth1Suite) TestConcurrentExchangeConsumesOneRequestAndResetClearsBothCredentialKinds() {
	consumer := s.consumer()
	request := s.request(consumer)
	verifier, err := s.service.AuthorizeOAuth1RequestToken(
		s.admin, request.ID, []app.OAuth1Role{{ID: app.AdminRoleID}}, nil,
	)
	s.Require().NoError(err)
	const attempts = 16
	start := make(chan struct{})
	results := make(chan error, attempts)
	for range attempts {
		go func() {
			<-start
			_, err := s.service.CreateOAuth1AccessToken(app.OAuth1Proof{
				ConsumerID: consumer.ID, TokenID: request.ID, Verifier: verifier,
				Verify: func(string, string, time.Time) error { return nil },
			})
			results <- err
		}()
	}
	close(start)
	wins := 0
	for range attempts {
		err := <-results
		if err == nil {
			wins++
		} else {
			s.ErrorIs(err, app.ErrNotFound)
		}
	}
	s.Equal(1, wins)
	access := s.resources.ListOAuth1AccessTokens(app.AdminUserID)
	s.Len(access, 1)
	another := s.request(consumer)
	s.service.Reset()
	_, found := s.resources.GetOAuth1RequestToken(another.ID)
	s.False(found)
	s.Empty(s.resources.ListOAuth1AccessTokens(app.AdminUserID))
	s.False(slices.ContainsFunc(s.resources.ListConsumers(), func(c domain.Consumer) bool { return c.ID == consumer.ID }))
}
