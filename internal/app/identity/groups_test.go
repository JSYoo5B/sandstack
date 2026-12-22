package identity_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

type groupSuite struct {
	suite.Suite
	service   *app.Service
	resources *store.Resources
	admin     string
	member    domain.Fixture
	memberAt  string
}

func TestGroups(t *testing.T) {
	suite.Run(t, new(groupSuite))
}

func (s *groupSuite) SetupTest() {
	fixture, credentials := testIdentity()
	s.resources = store.NewResources()
	service, err := app.New(app.Bootstrap{Fixture: fixture, FixturePassword: credentials.Password},
		time.Hour, time.Now, func() string { return "entropy" },
		s.resources, store.New(), store.NewApplicationCredentials(), nil)
	s.Require().NoError(err)
	next := 0
	service.WithResourceIDs(func() string {
		next++
		return fmt.Sprintf("%032x", next)
	})
	s.service = service
	admin, err := service.IssueAdminToken(false)
	s.Require().NoError(err)
	s.admin = admin.ID
	s.member = fixture
	memberToken, err := service.Authenticate(credentials)
	s.Require().NoError(err)
	s.memberAt = memberToken.ID
}

func (s *groupSuite) createGroup(body map[string]any) domain.GroupRecord {
	group, err := s.service.CreateGroup(s.admin, map[string]any{"group": body})
	s.Require().NoError(err)
	return group
}

func (s *groupSuite) createUser(name string) (domain.UserRecord, domain.Credentials) {
	user, err := s.service.CreateUser(s.admin, map[string]any{"user": map[string]any{
		"name": name, "domain_id": app.DefaultDomainID, "password": name + "-password",
	}})
	s.Require().NoError(err)
	return user, domain.Credentials{
		User:     domain.Selector{ID: user.ID},
		Scope:    projectScope(domain.Selector{ID: s.member.Project.ID}),
		Password: name + "-password",
	}
}

func (s *groupSuite) TestCreateAppliesKeystoneDefaults() {
	group := s.createGroup(map[string]any{"name": "  readers ", "team-name": "ops", "id": "ignored"})

	s.Equal("readers", group.Name)
	s.Equal(app.DefaultDomainID, group.DomainID)
	s.Require().NotNil(group.Description)
	s.Equal("", *group.Description)
	s.NotEqual("ignored", group.ID)
	s.Equal(domain.Attributes{"team_name": "ops"}, group.Extra)
}

func (s *groupSuite) TestCreateRejectsDuplicatesAndUnknownDomains() {
	s.createGroup(map[string]any{"name": "readers"})

	_, duplicate := s.service.CreateGroup(s.admin, map[string]any{"group": map[string]any{"name": "readers"}})
	_, unknown := s.service.CreateGroup(s.admin, map[string]any{"group": map[string]any{
		"name": "other", "domain_id": "missing",
	}})

	s.EqualError(duplicate, "Conflict occurred attempting to store group - "+
		"Duplicate entry found with name readers at domain ID default.")
	s.EqualError(unknown, "Could not find domain: missing.")
}

func (s *groupSuite) TestMemberCannotManageGroups() {
	_, createErr := s.service.CreateGroup(s.memberAt, map[string]any{"group": map[string]any{"name": "x"}})
	_, getErr := s.service.GetGroup(s.memberAt, "missing")
	deleteErr := s.service.DeleteGroup(s.memberAt, "missing")

	s.EqualError(createErr, "You are not authorized to perform the requested action: identity:create_group.")
	s.EqualError(getErr, "You are not authorized to perform the requested action: identity:get_group.")
	s.EqualError(deleteErr, "Could not find group: missing.")
}

func (s *groupSuite) TestUpdateMergesAttributesAndKeepsIdentity() {
	group := s.createGroup(map[string]any{"name": "readers", "tier": "one"})

	updated, err := s.service.UpdateGroup(s.admin, group.ID, map[string]any{"group": map[string]any{
		"name": " writers ", "description": nil, "id": group.ID, "zone": "a",
	}})
	_, idErr := s.service.UpdateGroup(s.admin, group.ID, map[string]any{"group": map[string]any{"id": "other"}})
	_, domainErr := s.service.UpdateGroup(s.admin, group.ID, map[string]any{"group": map[string]any{
		"domain_id": "other",
	}})
	_, missingErr := s.service.UpdateGroup(s.admin, "missing", map[string]any{"group": map[string]any{"name": "x"}})

	s.Require().NoError(err)
	s.Equal("writers", updated.Name)
	s.Nil(updated.Description)
	s.Equal(domain.Attributes{"tier": "one", "zone": "a"}, updated.Extra)
	s.EqualError(idErr, "Cannot change ID")
	s.EqualError(domainErr, "Cannot change Domain ID")
	s.EqualError(missingErr, "Could not find group: missing.")
}

func (s *groupSuite) TestListFiltersAndSortsByID() {
	second := s.createGroup(map[string]any{"name": "b"})
	first := s.createGroup(map[string]any{"name": "a"})

	all, _, err := s.service.ListGroups(s.admin, app.GroupFilter{}, app.PageRequest{})
	named, _, namedErr := s.service.ListGroups(s.admin, app.GroupFilter{Names: []string{"a"}}, app.PageRequest{})
	other, _, otherErr := s.service.ListGroups(s.admin, app.GroupFilter{DomainIDs: []string{"other"}}, app.PageRequest{})

	s.Require().NoError(err)
	s.Equal([]string{second.ID, first.ID}, groupIDs(all))
	s.Require().NoError(namedErr)
	s.Equal([]string{first.ID}, groupIDs(named))
	s.Require().NoError(otherErr)
	s.Empty(other)
}

func (s *groupSuite) TestMembershipAddCheckRemove() {
	group := s.createGroup(map[string]any{"name": "readers"})
	user, _ := s.createUser("alice")

	s.EqualError(s.service.CheckGroupMember(s.admin, group.ID, user.ID),
		"User '"+user.ID+"' not found in group '"+group.ID+"'")
	s.Require().NoError(s.service.AddGroupMember(s.admin, group.ID, user.ID))
	s.Require().NoError(s.service.AddGroupMember(s.admin, group.ID, user.ID))
	s.NoError(s.service.CheckGroupMember(s.admin, group.ID, user.ID))
	members, _, err := s.service.ListGroupUsers(s.admin, group.ID, app.GroupUserFilter{}, "")
	s.Require().NoError(err)
	s.Equal([]string{user.ID}, userIDs(members))
	groups, _, err := s.service.ListUserGroups(s.admin, user.ID, app.GroupFilter{}, "")
	s.Require().NoError(err)
	s.Equal([]string{group.ID}, groupIDs(groups))
	s.Require().NoError(s.service.RemoveGroupMember(s.admin, group.ID, user.ID))
	s.EqualError(s.service.RemoveGroupMember(s.admin, group.ID, user.ID),
		"User '"+user.ID+"' not found in group '"+group.ID+"'")
}

func (s *groupSuite) TestMembershipReportsMissingGroupBeforeUser() {
	group := s.createGroup(map[string]any{"name": "readers"})

	s.EqualError(s.service.AddGroupMember(s.admin, "missing", "missing"), "Could not find group: missing.")
	s.EqualError(s.service.AddGroupMember(s.admin, group.ID, "missing"), "Could not find user: missing.")
	s.EqualError(s.service.CheckGroupMember(s.memberAt, group.ID, s.member.User.ID),
		"You are not authorized to perform the requested action: identity:check_user_in_group.")
}

func (s *groupSuite) TestGroupGrantGivesAccessUntilMembershipIsRemoved() {
	group := s.createGroup(map[string]any{"name": "project-members"})
	user, credentials := s.createUser("bob")
	s.Require().True(s.resources.AddAssignment(domain.Assignment{
		RoleID: app.MemberRoleID, ActorKind: domain.ActorGroup, ActorID: group.ID,
		TargetKind: domain.TargetProject, TargetID: s.member.Project.ID,
	}))
	_, denied := s.service.Authenticate(credentials)
	s.Require().ErrorIs(denied, app.ErrNoProjectAccess)
	s.Require().NoError(s.service.AddGroupMember(s.admin, group.ID, user.ID))

	token, err := s.service.Authenticate(credentials)
	s.Require().NoError(err)
	s.Contains(roleIDs(token.Roles), app.MemberRoleID)
	s.Require().NoError(s.service.RemoveGroupMember(s.admin, group.ID, user.ID))

	s.ErrorIs(s.service.Validate(token.ID), app.ErrInvalidToken)
	_, again := s.service.Authenticate(credentials)
	s.ErrorIs(again, app.ErrNoProjectAccess)
}

func (s *groupSuite) TestRemovingMembershipRevokesTokensWithoutGroupGrants() {
	group := s.createGroup(map[string]any{"name": "plain"})
	s.Require().NoError(s.service.AddGroupMember(s.admin, group.ID, s.member.User.ID))

	s.Require().NoError(s.service.RemoveGroupMember(s.admin, group.ID, s.member.User.ID))

	s.ErrorIs(s.service.Validate(s.memberAt), app.ErrInvalidToken)
}

func (s *groupSuite) TestDeleteRevokesMemberTokensOnlyWhenGroupHasGrants() {
	plain := s.createGroup(map[string]any{"name": "plain"})
	granted := s.createGroup(map[string]any{"name": "granted"})
	s.Require().NoError(s.service.AddGroupMember(s.admin, plain.ID, s.member.User.ID))
	s.Require().NoError(s.service.AddGroupMember(s.admin, granted.ID, s.member.User.ID))
	s.Require().True(s.resources.AddAssignment(domain.Assignment{
		RoleID: app.ReaderRoleID, ActorKind: domain.ActorGroup, ActorID: granted.ID,
		TargetKind: domain.TargetSystem, TargetID: domain.SystemAll,
	}))

	s.Require().NoError(s.service.DeleteGroup(s.admin, plain.ID))
	s.NoError(s.service.Validate(s.memberAt))
	s.Require().NoError(s.service.DeleteGroup(s.admin, granted.ID))

	s.ErrorIs(s.service.Validate(s.memberAt), app.ErrInvalidToken)
	s.Empty(s.resources.AssignmentGraph().Direct(domain.AssignmentFilter{GroupID: granted.ID}))
	_, err := s.service.GetGroup(s.admin, granted.ID)
	s.EqualError(err, "Could not find group: "+granted.ID+".")
}

func (s *groupSuite) TestListGroupUsersFilters() {
	group := s.createGroup(map[string]any{"name": "readers"})
	alice, _ := s.createUser("alice")
	bob, _ := s.createUser("bob")
	disabled, found := s.resources.GetUser(alice.ID)
	s.Require().True(found)
	disabled.Enabled = false
	s.Require().True(s.resources.UpdateUser(disabled))
	for _, user := range []domain.UserRecord{alice, bob} {
		s.Require().NoError(s.service.AddGroupMember(s.admin, group.ID, user.ID))
	}

	enabled, _, err := s.service.ListGroupUsers(s.admin, group.ID, app.GroupUserFilter{Enabled: []string{"true"}}, "")
	s.Require().NoError(err)
	s.Equal([]string{bob.ID}, userIDs(enabled))
	named, _, err := s.service.ListGroupUsers(s.admin, group.ID, app.GroupUserFilter{Names: []string{"alice"}}, "")
	s.Require().NoError(err)
	s.Equal([]string{alice.ID}, userIDs(named))
}

func (s *groupSuite) TestListGroupUsersPasswordExpiryFilter() {
	group := s.createGroup(map[string]any{"name": "readers"})
	user, _ := s.createUser("alice")
	s.Require().NoError(s.service.AddGroupMember(s.admin, group.ID, user.ID))

	expiring, _, err := s.service.ListGroupUsers(s.admin, group.ID, app.GroupUserFilter{
		PasswordExpiresAt: []string{"lt:2030-01-01T00:00:00Z"},
	}, "")
	_, _, badTime := s.service.ListGroupUsers(s.admin, "missing", app.GroupUserFilter{
		PasswordExpiresAt: []string{"lt:soon"},
	}, "")
	_, _, badOperator := s.service.ListGroupUsers(s.admin, group.ID, app.GroupUserFilter{
		PasswordExpiresAt: []string{"xx:2030-01-01T00:00:00Z"},
	}, "")

	s.Require().NoError(err)
	s.Empty(expiring)
	s.EqualError(badTime, "Timestamp not in expected format. The server could not comply with the request "+
		"since it is either malformed or otherwise incorrect. The client is assumed to be in error.")
	s.EqualError(badOperator, "The given operator xx is not valid. It must be one of the following: "+
		"'eq', 'neq', 'lt', 'lte', 'gt', or 'gte'.")
}

func (s *groupSuite) TestListUserGroupsFiltersByName() {
	first := s.createGroup(map[string]any{"name": "a"})
	second := s.createGroup(map[string]any{"name": "b"})
	for _, group := range []domain.GroupRecord{first, second} {
		s.Require().NoError(s.service.AddGroupMember(s.admin, group.ID, s.member.User.ID))
	}

	groups, _, err := s.service.ListUserGroups(s.admin, s.member.User.ID, app.GroupFilter{Names: []string{"b"}}, "")

	s.Require().NoError(err)
	s.Equal([]string{second.ID}, groupIDs(groups))
}

func groupIDs(groups []domain.GroupRecord) []string {
	ids := make([]string, 0, len(groups))
	for _, group := range groups {
		ids = append(ids, group.ID)
	}
	return ids
}

func userIDs(users []domain.UserRecord) []string {
	ids := make([]string, 0, len(users))
	for _, user := range users {
		ids = append(ids, user.ID)
	}
	return ids
}
