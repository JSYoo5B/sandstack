package identity_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

type userAdminSuite struct {
	suite.Suite
	service *app.Service
	now     time.Time
	admin   string
	member  domain.Fixture
	ids     int
}

func TestUserAdministration(t *testing.T) {
	suite.Run(t, new(userAdminSuite))
}

func (s *userAdminSuite) SetupTest() {
	fixture, credentials := testIdentity()
	s.now = time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	s.ids = 0
	service, err := app.New(app.Bootstrap{Fixture: fixture, FixturePassword: credentials.Password},
		time.Hour, func() time.Time { return s.now }, func() string { return "entropy" },
		store.NewResources(), store.New(), store.NewApplicationCredentials(), nil)
	s.Require().NoError(err)
	s.service = service.WithResourceIDs(func() string {
		s.ids++
		return "u" + string(rune('a'+s.ids))
	})
	admin, err := s.service.IssueAdminToken(false)
	s.Require().NoError(err)
	s.admin = admin.ID
	s.member = fixture
}

func (s *userAdminSuite) createUser(body map[string]any) domain.UserRecord {
	user, err := s.service.CreateUser(s.admin, map[string]any{"user": body})
	s.Require().NoError(err)
	return user
}

func (s *userAdminSuite) passwordToken(userID, password string) (domain.Token, error) {
	return s.service.Authenticate(domain.Credentials{User: domain.Selector{ID: userID}, Password: password})
}

func (s *userAdminSuite) memberToken() string {
	_, credentials := testIdentity()
	token, err := s.service.Authenticate(credentials)
	s.Require().NoError(err)
	return token.ID
}

func (s *userAdminSuite) TestCreateNormalizesKeysAndDropsNullOptions() {
	user := s.createUser(map[string]any{
		"name": "  alice  ", "password": "pw", "description": "first", "x-team": "blue", "extra": "ignored",
		"options": map[string]any{"lock_password": true, "ignore_password_expiry": nil},
	})

	s.Equal("alice", user.Name)
	s.Equal(domain.Attributes{"lock_password": true}, user.Options)
	s.Equal(domain.Attributes{"description": "first", "x_team": "blue"}, user.Extra)
	s.Nil(user.PasswordExpiresAt())
}

func (s *userAdminSuite) TestUpdateMergesAttributesAndOptions() {
	user := s.createUser(map[string]any{
		"name": "bob", "description": "old", "options": map[string]any{"lock_password": true},
	})

	updated, err := s.service.UpdateUser(s.admin, user.ID, map[string]any{"user": map[string]any{
		"name": " robert ", "email": "r@example.test", "id": user.ID, "domain_id": user.DomainID,
		"options": map[string]any{"lock_password": nil, "ignore_lockout_failure_attempts": true},
	}})

	s.Require().NoError(err)
	s.Equal("robert", updated.Name)
	s.Equal(domain.Attributes{"description": "old", "email": "r@example.test"}, updated.Extra)
	s.Equal(domain.Attributes{"ignore_lockout_failure_attempts": true}, updated.Options)
}

func (s *userAdminSuite) TestUpdateRejectsIdentityChanges() {
	user := s.createUser(map[string]any{"name": "carol"})
	s.createUser(map[string]any{"name": "dave"})

	for name, test := range map[string]struct {
		body    map[string]any
		message string
	}{
		"other id":       {body: map[string]any{"id": "other"}, message: "Cannot change ID"},
		"null id":        {body: map[string]any{"id": nil}, message: "Cannot change user ID"},
		"other domain":   {body: map[string]any{"domain_id": "other"}, message: "Cannot change Domain ID"},
		"federated user": {body: map[string]any{"federated": []any{map[string]any{"idp_id": "idp"}}}, message: "Could not find Identity Provider: idp"},
		"duplicate name": {body: map[string]any{"name": "dave"}, message: "Conflict occurred attempting to store user - Duplicate entry found with name dave."},
	} {
		s.Run(name, func() {
			_, err := s.service.UpdateUser(s.admin, user.ID, map[string]any{"user": test.body})

			s.EqualError(err, test.message)
		})
	}
}

func (s *userAdminSuite) TestUpdateChecksPolicyBeforeExistence() {
	member := s.memberToken()

	_, memberErr := s.service.UpdateUser(member, "missing", map[string]any{"user": map[string]any{"name": "x"}})
	_, adminErr := s.service.UpdateUser(s.admin, "missing", map[string]any{"user": map[string]any{"name": "x"}})

	s.ErrorIs(memberErr, app.ErrForbidden)
	s.EqualError(adminErr, "Could not find user: missing.")
}

func (s *userAdminSuite) TestDisablingUserRevokesTokensPermanently() {
	user := s.createUser(map[string]any{"name": "erin", "password": "pw"})
	token, err := s.passwordToken(user.ID, "pw")
	s.Require().NoError(err)

	_, disableErr := s.service.UpdateUser(s.admin, user.ID, map[string]any{"user": map[string]any{"enabled": false}})
	_, enableErr := s.service.UpdateUser(s.admin, user.ID, map[string]any{"user": map[string]any{"enabled": true}})

	s.Require().NoError(disableErr)
	s.Require().NoError(enableErr)
	s.ErrorIs(s.service.Validate(token.ID), app.ErrInvalidToken)
	_, reauthErr := s.passwordToken(user.ID, "pw")
	s.NoError(reauthErr)
}

func (s *userAdminSuite) TestUnchangedEnabledAndNullPasswordKeepTokens() {
	user := s.createUser(map[string]any{"name": "frank", "password": "pw"})
	token, err := s.passwordToken(user.ID, "pw")
	s.Require().NoError(err)

	_, updateErr := s.service.UpdateUser(s.admin, user.ID, map[string]any{"user": map[string]any{
		"enabled": true, "password": nil,
	}})

	s.Require().NoError(updateErr)
	s.NoError(s.service.Validate(token.ID))
	_, reauthErr := s.passwordToken(user.ID, "pw")
	s.ErrorIs(reauthErr, app.ErrInvalidCredentials)
}

func (s *userAdminSuite) TestAdminPasswordResetRevokesTokens() {
	user := s.createUser(map[string]any{"name": "gina", "password": "old"})
	token, err := s.passwordToken(user.ID, "old")
	s.Require().NoError(err)

	_, updateErr := s.service.UpdateUser(s.admin, user.ID, map[string]any{"user": map[string]any{"password": "new"}})

	s.Require().NoError(updateErr)
	s.ErrorIs(s.service.Validate(token.ID), app.ErrInvalidToken)
	_, oldErr := s.passwordToken(user.ID, "old")
	s.ErrorIs(oldErr, app.ErrInvalidCredentials)
	_, newErr := s.passwordToken(user.ID, "new")
	s.NoError(newErr)
}

func (s *userAdminSuite) TestChangePasswordHonorsUserState() {
	locked := s.createUser(map[string]any{
		"name": "henry", "password": "pw", "options": map[string]any{"lock_password": true},
	})
	disabled := s.createUser(map[string]any{"name": "iris", "password": "pw", "enabled": false})

	wrongErr := s.service.ChangePassword(disabled.ID, "wrong", "next")
	disabledErr := s.service.ChangePassword(disabled.ID, "pw", "next")
	lockedErr := s.service.ChangePassword(locked.ID, "pw", "next")
	_, resetErr := s.service.UpdateUser(s.admin, locked.ID, map[string]any{"user": map[string]any{"password": "reset"}})

	s.ErrorIs(wrongErr, app.ErrInvalidCredentials)
	s.EqualError(disabledErr, "The account is disabled for user: "+disabled.ID+".")
	s.EqualError(lockedErr, "You cannot change your password at this time due to password policy disallowing "+
		"password changes. Please contact your administrator to reset your password.")
	s.NoError(resetErr)
}

func (s *userAdminSuite) TestRevokeUserTokens() {
	user := s.createUser(map[string]any{"name": "jack", "password": "pw"})
	first, err := s.passwordToken(user.ID, "pw")
	s.Require().NoError(err)
	second, err := s.passwordToken(user.ID, "pw")
	s.Require().NoError(err)
	member := s.memberToken()

	memberErr := s.service.RevokeUserTokens(member, user.ID)
	missingMemberErr := s.service.RevokeUserTokens(member, "missing")
	missingAdminErr := s.service.RevokeUserTokens(s.admin, "missing")
	ownErr := s.service.RevokeUserTokens(first.ID, user.ID)

	s.ErrorIs(memberErr, app.ErrForbidden)
	s.ErrorIs(missingMemberErr, app.ErrForbidden)
	s.EqualError(missingAdminErr, "Could not find user: missing.")
	s.Require().NoError(ownErr)
	s.ErrorIs(s.service.Validate(first.ID), app.ErrInvalidToken)
	s.ErrorIs(s.service.Validate(second.ID), app.ErrInvalidToken)
	s.NoError(s.service.Validate(member))
}

func (s *userAdminSuite) listNames(filters ...app.ListFilter) []string {
	page, err := s.service.ListUsers(s.admin, app.UserListRequest{Filters: filters})
	s.Require().NoError(err)
	names := []string{}
	for _, user := range page.Users {
		if user.DomainID == app.DefaultDomainID && user.ID != app.AdminUserID {
			names = append(names, user.Name)
		}
	}
	return names
}

func (s *userAdminSuite) TestListFilters() {
	s.createUser(map[string]any{"name": "Kate", "password": "pw"})
	s.createUser(map[string]any{"name": "kat_e", "enabled": false})

	exact := s.listNames(app.ListFilter{Name: "name", Value: "Kate", Comparator: "equals"})
	disabled := s.listNames(app.ListFilter{Name: "enabled", Value: "no", Comparator: "equals"})
	sensitive := s.listNames(app.ListFilter{Name: "name", Value: "kat", Comparator: "startswith", CaseSensitive: true})
	insensitive := s.listNames(app.ListFilter{Name: "name", Value: "KAT_", Comparator: "startswith"})
	unknown := s.listNames(app.ListFilter{Name: "name", Value: "zzz", Comparator: "fuzzy"})
	federated := s.listNames(app.ListFilter{Name: "idp_id", Value: "idp", Comparator: "equals"})

	s.Equal([]string{"Kate"}, exact)
	s.Equal([]string{"kat_e"}, disabled)
	s.Equal([]string{"kat_e"}, sensitive)
	s.Equal([]string{"Kate", "kat_e"}, insensitive)
	s.Equal([]string{"Kate", "kat_e"}, unknown)
	s.Empty(federated)
}

func (s *userAdminSuite) TestListFiltersPasswordExpiryHistory() {
	changed := s.createUser(map[string]any{"name": "leo", "password": "one"})
	s.createUser(map[string]any{"name": "mia", "password": "one"})
	changedAt := s.now
	_, err := s.service.UpdateUser(s.admin, changed.ID, map[string]any{"user": map[string]any{"password": "two"}})
	s.Require().NoError(err)
	s.now = s.now.Add(time.Minute)

	before := s.listNames(app.ListFilter{Name: "password_expires_at", Value: "lt:2027-01-01T00:00:00Z"})
	exact := s.listNames(app.ListFilter{Name: "password_expires_at", Value: changedAt.Format(time.RFC3339)})
	after := s.listNames(app.ListFilter{Name: "password_expires_at", Value: "gt:2026-12-05T10:00:00Z"})

	s.Equal([]string{"leo"}, before)
	s.Equal([]string{"leo"}, exact)
	s.Empty(after)
	for _, value := range []string{
		"gt:2000", "gt:20000102", "gt:2000-1-2", "gt:20000102T0304Z", "gt:2000-01-02T03Z",
		"gt:2000-01-02 03:04:05,5+0900", "gt:2000-01-02T03:04:05-03",
	} {
		s.Equal([]string{"leo"}, s.listNames(app.ListFilter{Name: "password_expires_at", Value: value}), value)
	}
}

func (s *userAdminSuite) TestListFailsWhenPasswordExpiryFilterLeavesTheCalendar() {
	_, err := s.service.ListUsers(s.admin, app.UserListRequest{Filters: []app.ListFilter{
		{Name: "password_expires_at", Value: "gt:0001-01-01T00:00:00+01:00", Comparator: "equals"},
	}})

	s.ErrorIs(err, app.ErrUnexpected)
}

func (s *userAdminSuite) TestListRejectsInvalidPasswordExpiryFilters() {
	for value, message := range map[string]string{
		"xx:2026-12-05T10:00:00Z": "The given operator xx is not valid. It must be one of the following: " +
			"'eq', 'neq', 'lt', 'lte', 'gt', or 'gte'.",
		"lt:yesterday": "Timestamp not in expected format. The server could not comply with the request since " +
			"it is either malformed or otherwise incorrect. The client is assumed to be in error.",
		"lt:2026-13-01": "Timestamp not in expected format. The server could not comply with the request since " +
			"it is either malformed or otherwise incorrect. The client is assumed to be in error.",
	} {
		_, err := s.service.ListUsers(s.admin, app.UserListRequest{Filters: []app.ListFilter{
			{Name: "password_expires_at", Value: value, Comparator: "equals"},
		}})

		s.EqualError(err, message, value)
	}
}

func (s *userAdminSuite) TestListPagesByID() {
	for _, name := range []string{"n1", "n2", "n3"} {
		s.createUser(map[string]any{"name": name})
	}
	limit := 2

	first, firstErr := s.service.ListUsers(s.admin, app.UserListRequest{Limit: &limit})
	s.Require().NoError(firstErr)
	second, secondErr := s.service.ListUsers(s.admin, app.UserListRequest{
		Limit: &limit, Marker: first.Users[1].ID,
	})
	_, markerErr := s.service.ListUsers(s.admin, app.UserListRequest{Marker: "missing"})

	s.Require().NoError(secondErr)
	s.Len(first.Users, 2)
	s.True(first.Truncated)
	s.Less(first.Users[0].ID, first.Users[1].ID)
	s.Less(first.Users[1].ID, second.Users[0].ID)
	s.True(second.Truncated)
	s.EqualError(markerErr, "Marker missing could not be found.")
	s.ErrorIs(markerErr, app.ErrNotFound)
}

func (s *userAdminSuite) TestMemberCannotListUsers() {
	_, err := s.service.ListUsers(s.memberToken(), app.UserListRequest{})

	s.ErrorIs(err, app.ErrForbidden)
}

func TestUserSetPasswordExpiresOnlyTheRetainedHistory(t *testing.T) {
	first := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	user := domain.UserRecord{}

	user.SetPassword(domain.Password{Hash: []byte("1"), CreatedAt: first}, first)
	user.SetPassword(domain.Password{Hash: []byte("2"), CreatedAt: first.Add(time.Hour)}, first.Add(time.Hour))
	user.SetPassword(domain.Password{Hash: []byte("3"), CreatedAt: first.Add(2 * time.Hour)}, first.Add(2*time.Hour))

	require.Len(t, user.Passwords, 2)
	assert.Equal(t, []byte("2"), user.Passwords[0].Hash)
	require.NotNil(t, user.Passwords[0].ExpiresAt)
	assert.Equal(t, first.Add(2*time.Hour), *user.Passwords[0].ExpiresAt)
	assert.Nil(t, user.PasswordExpiresAt())
}
