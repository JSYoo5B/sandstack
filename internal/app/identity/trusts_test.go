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

const trusteePassword = "trustee-password"

type trustSuite struct {
	suite.Suite
	service  *app.Service
	fixture  domain.Fixture
	login    domain.Credentials
	admin    string
	trustor  string
	trustee  string
	now      time.Time
	sequence int
}

func TestTrusts(t *testing.T) {
	suite.Run(t, new(trustSuite))
}

func (s *trustSuite) SetupTest() {
	s.fixture, s.login = testIdentity()
	s.now = time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	service, err := app.New(app.Bootstrap{Fixture: s.fixture, FixturePassword: s.login.Password},
		time.Hour, func() time.Time { return s.now }, func() string { return "entropy" },
		store.NewResources(), store.New(), store.NewApplicationCredentials(), bytes.NewReader(sequentialBytes(1024)))
	s.Require().NoError(err)
	s.sequence = 0
	s.service = service.WithResourceIDs(func() string {
		s.sequence++
		return fmt.Sprintf("generated-%02d", s.sequence)
	})
	admin, err := s.service.IssueAdminToken(false)
	s.Require().NoError(err)
	s.admin = admin.ID
	trustor, err := s.service.Authenticate(s.login)
	s.Require().NoError(err)
	s.trustor = trustor.ID
	s.trustee = s.createUser("trustee")
}

func (s *trustSuite) createUser(name string) string {
	created, err := s.service.CreateUser(s.admin, map[string]any{"user": map[string]any{
		"name": name, "domain_id": app.DefaultDomainID, "password": trusteePassword,
	}})
	s.Require().NoError(err)
	return created.ID
}

func (s *trustSuite) trustBody(trustee string, extra map[string]any) map[string]any {
	body := map[string]any{
		"trustor_user_id": s.fixture.User.ID,
		"trustee_user_id": trustee,
		"project_id":      s.fixture.Project.ID,
		"impersonation":   false,
		"roles":           []any{map[string]any{"name": "member"}},
	}
	for key, value := range extra {
		body[key] = value
	}
	return map[string]any{"trust": body}
}

func (s *trustSuite) createTrust(extra map[string]any) app.Trust {
	trust, err := s.service.CreateTrust(s.trustor, s.trustBody(s.trustee, extra))
	s.Require().NoError(err)
	return trust
}

func (s *trustSuite) trustToken(userID, trustID string) (domain.Token, error) {
	return s.service.Authenticate(domain.Credentials{
		User:     domain.Selector{ID: userID},
		Password: trusteePassword,
		Scope:    domain.Scope{TrustID: trustID},
	})
}

func tokenRoleNames(roles []domain.Role) []string {
	names := make([]string, 0, len(roles))
	for _, role := range roles {
		names = append(names, role.Name)
	}
	return names
}

func (s *trustSuite) TestTrustScopedTokenDelegatesTrustorRoles() {
	trust := s.createTrust(map[string]any{"extra": "kept"})

	token, err := s.trustToken(s.trustee, trust.ID)

	s.Require().NoError(err)
	s.Equal("generated-02", trust.ID)
	s.Equal(domain.MaxRedelegationCount-domain.MaxRedelegationCount, trust.RedelegationCount)
	s.Equal(domain.Attributes{"extra": "kept"}, trust.Extra)
	s.Equal([]string{app.MemberRoleID}, trust.RoleIDs)
	s.Equal(&domain.TokenTrust{
		ID: trust.ID, TrustorUserID: s.fixture.User.ID, TrusteeUserID: s.trustee,
	}, token.Trust)
	s.Equal(s.trustee, token.User.ID)
	s.Equal(s.fixture.Project.ID, token.Project.ID)
	s.ElementsMatch([]string{"member", "reader"}, tokenRoleNames(token.Roles))
	s.Len(token.TrustRoles, 2)
	s.Equal([]string{"password"}, token.Methods)
}

func (s *trustSuite) TestImpersonationTokenActsAsTrustor() {
	trust := s.createTrust(map[string]any{"impersonation": true})

	token, err := s.trustToken(s.trustee, trust.ID)
	s.Require().NoError(err)
	user, userErr := s.service.UserForToken(token.ID)

	s.Equal(s.fixture.User.ID, token.User.ID)
	s.True(token.Trust.Impersonation)
	s.Require().NoError(userErr)
	s.Equal(s.fixture.User.ID, user)
}

func (s *trustSuite) TestOnlyTheTrusteeCanUseTheTrust() {
	trust := s.createTrust(nil)
	other := s.createUser("other")

	_, err := s.trustToken(other, trust.ID)

	s.Equal(app.RefusedError{Message: "You are not authorized to perform the requested action."}, err)
}

func (s *trustSuite) TestRemainingUsesAreConsumedPerToken() {
	trust := s.createTrust(map[string]any{"remaining_uses": int64(1)})

	first, firstErr := s.trustToken(s.trustee, trust.ID)
	_, secondErr := s.trustToken(s.trustee, trust.ID)
	_, getErr := s.service.GetTrust(s.admin, trust.ID)

	s.Require().NoError(firstErr)
	s.Require().NoError(s.service.Validate(first.ID))
	s.ErrorIs(secondErr, app.ErrInvalidCredentials)
	s.Equal(app.NotFoundError{Kind: "trust", ID: trust.ID}, getErr)
}

func (s *trustSuite) TestExpiredTrustStopsTokens() {
	expiresAt := s.now.Add(30 * time.Minute)
	trust := s.createTrust(map[string]any{"expires_at": expiresAt.Format("2006-01-02T15:04:05.000000Z")})
	token, err := s.trustToken(s.trustee, trust.ID)
	s.Require().NoError(err)

	s.now = s.now.Add(31 * time.Minute)
	_, expiredErr := s.trustToken(s.trustee, trust.ID)

	s.Equal(expiresAt, token.ExpiresAt)
	s.ErrorIs(s.service.Validate(token.ID), app.ErrInvalidToken)
	s.ErrorIs(expiredErr, app.ErrInvalidCredentials)
}

func (s *trustSuite) TestRevokedTrustorRoleInvalidatesTrustTokens() {
	trust := s.createTrust(nil)
	token, err := s.trustToken(s.trustee, trust.ID)
	s.Require().NoError(err)

	s.Require().NoError(s.service.DeleteProjectUserGrant(s.admin, app.ProjectUserGrant{
		ProjectID: s.fixture.Project.ID, UserID: s.fixture.User.ID, RoleID: app.MemberRoleID,
	}))

	s.ErrorIs(s.service.Validate(token.ID), app.ErrInvalidToken)
}

func (s *trustSuite) TestTrustScopedProofCannotIssueTokens() {
	trust := s.createTrust(nil)
	token, err := s.trustToken(s.trustee, trust.ID)
	s.Require().NoError(err)

	_, proofErr := s.service.AuthenticateToken(domain.TokenAuth{ID: token.ID})

	s.Equal(app.RefusedError{Message: "You are not authorized to perform the requested action: " +
		"Using trust-scoped token to create another token. Create a new trust-scoped token instead."}, proofErr)
}

func (s *trustSuite) TestRedelegationChainsAndDeletesTogether() {
	parent := s.createTrust(map[string]any{"impersonation": true, "allow_redelegation": true})
	third := s.createUser("third")
	token, err := s.trustToken(s.trustee, parent.ID)
	s.Require().NoError(err)

	child, childErr := s.service.CreateTrust(token.ID, s.trustBody(third, map[string]any{
		"impersonation": true, "allow_redelegation": true,
	}))
	_, usesErr := s.service.CreateTrust(token.ID, s.trustBody(third, map[string]any{
		"allow_redelegation": true, "remaining_uses": int64(2),
	}))
	deleteErr := s.service.DeleteTrust(s.trustor, parent.ID)
	_, childGetErr := s.service.GetTrust(s.admin, child.ID)

	s.Equal(domain.MaxRedelegationCount, parent.RedelegationCount)
	s.Require().NoError(childErr)
	s.Equal(parent.ID, child.RedelegatedTrustID)
	s.Equal(domain.MaxRedelegationCount-1, child.RedelegationCount)
	s.Equal(app.ValidationError{Message: "remaining_uses must not be set if redelegation is allowed"}, usesErr)
	s.Require().NoError(deleteErr)
	s.Equal(app.NotFoundError{Kind: "trust", ID: child.ID}, childGetErr)
	s.ErrorIs(s.service.Validate(token.ID), app.ErrInvalidToken)
}

func (s *trustSuite) TestRedelegationChecksTheOriginalTrustorRoles() {
	parent := s.createTrust(map[string]any{"allow_redelegation": true})
	third := s.createUser("third")
	token, err := s.trustToken(s.trustee, parent.ID)
	s.Require().NoError(err)

	_, ownRolesErr := s.service.CreateTrust(token.ID, s.trustBody(third, map[string]any{
		"trustor_user_id": s.trustee,
	}))
	child, childErr := s.service.CreateTrust(token.ID, s.trustBody(third, map[string]any{
		"trustor_user_id": s.trustee, "redelegated_trust_id": parent.ID,
	}))

	s.Equal(app.NotFoundError{Kind: "role", ID: app.MemberRoleID}, ownRolesErr)
	s.Require().NoError(childErr)
	s.Equal(parent.ID, child.RedelegatedTrustID)
	s.Equal(s.trustee, child.TrustorUserID)
}

func (s *trustSuite) TestCreateTrustRefusals() {
	unheld, unheldErr := s.service.CreateTrust(s.trustor, s.trustBody(s.trustee, map[string]any{
		"roles": []any{map[string]any{"id": app.AdminRoleID}},
	}))
	_, rolelessErr := s.service.CreateTrust(s.trustor, s.trustBody(s.trustee, map[string]any{"roles": []any{}}))
	_, foreignErr := s.service.CreateTrust(s.trustor, s.trustBody(s.trustee, map[string]any{
		"trustor_user_id": s.trustee,
	}))
	_, unknownErr := s.service.CreateTrust(s.trustor, s.trustBody("missing", nil))
	_, pastErr := s.service.CreateTrust(s.trustor, s.trustBody(s.trustee, map[string]any{
		"expires_at": "2000-01-01T00:00:00",
	}))
	_, namedErr := s.service.CreateTrust(s.trustor, s.trustBody(s.trustee, map[string]any{
		"roles": []any{map[string]any{"name": "undefined"}},
	}))

	s.Empty(unheld.ID)
	s.Equal(app.NotFoundError{Kind: "role", ID: app.AdminRoleID}, unheldErr)
	s.Equal(app.RefusedError{Message: "You are not authorized to perform the requested action: " +
		"At least one role should be specified."}, rolelessErr)
	s.Equal(app.ForbiddenActionError{Action: "identity:create_trust"}, foreignErr)
	s.Equal(app.NotFoundError{Kind: "user", ID: "missing"}, unknownErr)
	s.ErrorIs(pastErr, app.ErrValidation)
	s.Equal(app.UnknownRoleError{Name: "undefined"}, namedErr)
}

func (s *trustSuite) TestTrustReadsFollowPolicy() {
	trust := s.createTrust(nil)
	outsider := s.createUser("outsider")
	s.Require().NoError(s.service.CreateProjectUserGrant(s.admin, app.ProjectUserGrant{
		ProjectID: s.fixture.Project.ID, UserID: outsider, RoleID: app.MemberRoleID,
	}))
	outsiderToken, err := s.service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: outsider}, Password: trusteePassword,
		Scope: domain.Scope{Project: domain.Selector{ID: s.fixture.Project.ID}},
	})
	s.Require().NoError(err)

	trusteeView, trusteeErr := s.service.GetTrust(s.trustTokenFor(), trust.ID)
	_, outsiderErr := s.service.GetTrust(outsiderToken.ID, trust.ID)
	_, missingErr := s.service.GetTrust(outsiderToken.ID, "missing")
	all, listErr := s.service.ListTrusts(s.admin, app.TrustFilter{})
	mine, mineErr := s.service.ListTrusts(s.trustor, app.TrustFilter{
		Present: true, TrustorUserID: s.fixture.User.ID,
	})
	_, othersErr := s.service.ListTrusts(outsiderToken.ID, app.TrustFilter{
		Present: true, TrustorUserID: s.fixture.User.ID,
	})
	unfiltered, unfilteredErr := s.service.ListTrusts(s.admin, app.TrustFilter{Present: true})
	role, roleErr := s.service.GetTrustRole(s.trustor, trust.ID, app.MemberRoleID)
	_, unlistedErr := s.service.GetTrustRole(s.trustor, trust.ID, app.ReaderRoleID)

	s.Require().NoError(trusteeErr)
	s.Equal(trust.ID, trusteeView.ID)
	s.Equal(app.ForbiddenActionError{Action: "identity:get_trust"}, outsiderErr)
	s.Equal(app.NotFoundError{Kind: "trust", ID: "missing"}, missingErr)
	s.Require().NoError(listErr)
	s.Len(all, 1)
	s.Require().NoError(mineErr)
	s.Len(mine, 1)
	s.Equal(app.ForbiddenActionError{Action: "identity:list_trusts_for_trustor"}, othersErr)
	s.Require().NoError(unfilteredErr)
	s.Empty(unfiltered)
	s.Require().NoError(roleErr)
	s.Equal("member", role.Name)
	s.Equal(app.NotFoundError{Kind: "role", ID: app.ReaderRoleID}, unlistedErr)
}

func (s *trustSuite) trustTokenFor() string {
	token, err := s.service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: s.trustee}, Password: trusteePassword,
	})
	s.Require().NoError(err)
	return token.ID
}

func (s *trustSuite) TestDeletingAUserDeletesItsTrusts() {
	trust := s.createTrust(nil)

	s.Require().NoError(s.service.DeleteUser(s.admin, s.trustee))
	_, err := s.service.GetTrust(s.admin, trust.ID)

	s.Equal(app.NotFoundError{Kind: "trust", ID: trust.ID}, err)
}

func (s *trustSuite) TestApplicationCredentialTokensCannotManageTrusts() {
	_, secret, err := s.service.CreateApplicationCredential(s.trustor, s.fixture.User.ID,
		domain.ApplicationCredentialRequest{Name: "delegate"})
	s.Require().NoError(err)
	credentials, err := s.service.ListApplicationCredentials(s.trustor, s.fixture.User.ID, "delegate")
	s.Require().NoError(err)
	token, err := s.service.AuthenticateApplicationCredential(domain.ApplicationCredentialAuth{
		ID: credentials[0].ID, Secret: secret,
	})
	s.Require().NoError(err)

	_, createErr := s.service.CreateTrust(token.ID, s.trustBody(s.trustee, nil))

	s.Equal(app.RefusedError{Message: "You are not authorized to perform the requested action: " +
		"Delegated tokens cannot manage trusts.."}, createErr)
}
