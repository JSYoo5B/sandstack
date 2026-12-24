package identity_test

import (
	"math/big"
	"testing"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

const federatedRules = `[{
	"remote": [{"type": "UserName"}, {"type": "Mail"}],
	"local": [
		{"user": {"name": "{0}", "email": "{1}"}},
		{"group": {"name": "operators", "domain": {"id": "provider-domain"}}},
		{"group": {"name": "absent", "domain": {"name": "Provider"}}},
		{"projects": [{"name": "sandbox", "roles": [{"name": "member"}]}]}
	]
}]`

type federatedSuite struct {
	suite.Suite
	federatedUserListFixture
	provider domain.IdentityProvider
}

func TestFederatedAuthentication(t *testing.T) {
	suite.Run(t, new(federatedSuite))
}

func (s *federatedSuite) SetupTest() {
	s.federatedUserListFixture = newFederatedUserListFixture(s.T())
	s.service.WithResourceIDs(idSequence("first-project", "second-project"))
	s.provider = domain.IdentityProvider{ID: "corp", DomainID: "provider-domain", Enabled: true}
	require.True(s.T(), s.resources.CreateDomain(domain.DomainRecord{
		ID: "provider-domain", Name: "Provider", Enabled: true,
	}))
	require.True(s.T(), s.resources.CreateIdentityProvider(s.provider))
	require.True(s.T(), s.resources.CreateProtocol(domain.FederationProtocol{
		ID: "saml2", IdentityProviderID: "corp", MappingID: "rules",
	}))
	require.True(s.T(), s.resources.CreateGroup(domain.GroupRecord{
		ID: "operators-id", Name: "operators", DomainID: "provider-domain",
	}))
	mapping := rulesFromJSON(s.T(), "1.0", federatedRules)
	mapping.ID = "rules"
	require.True(s.T(), s.resources.CreateMapping(mapping))
}

func (s *federatedSuite) signIn(name, mail string) (app.FederatedAuthentication, error) {
	return s.service.AuthenticateFederatedUser("corp", "saml2", map[string]any{"UserName": name, "Mail": mail})
}

func (s *federatedSuite) rules(version, document string) {
	mapping := rulesFromJSON(s.T(), version, document)
	mapping.ID = "rules"
	require.True(s.T(), s.resources.UpdateMapping(mapping))
}

func (s *federatedSuite) projectRoles(userID string) map[string][]string {
	roles := map[string][]string{}
	for _, assignment := range s.resources.AssignmentGraph().Assignments {
		if assignment.ActorID == userID {
			project, _ := s.resources.GetProject(assignment.TargetID)
			roles[project.Name] = append(roles[project.Name], assignment.RoleID)
		}
	}
	return roles
}

func (s *federatedSuite) TestCreatesShadowUserGroupsAndProjects() {
	result, err := s.signIn("Jane Doe", "jane@example.test")

	s.Require().NoError(err)
	s.Len(result.User.ID, 64)
	s.Equal("Jane Doe", result.User.Name)
	s.Equal("provider-domain", result.User.DomainID)
	s.Equal("jane@example.test", result.User.Extra["email"])
	s.Equal([]string{"operators-id"}, result.GroupIDs)
	s.Require().Len(result.User.Federated, 1)
	s.Equal("Jane%20Doe", result.User.Federated[0].Protocols[0].UniqueID)
	s.Equal(map[string][]string{"sandbox": {app.MemberRoleID}}, s.projectRoles(result.User.ID))
}

func (s *federatedSuite) TestRepeatedSignInReusesTheUser() {
	first, err := s.signIn("jane", "jane@example.test")
	s.Require().NoError(err)

	second, err := s.signIn("jane", "new@example.test")

	s.Require().NoError(err)
	s.Equal(first.User.ID, second.User.ID)
	s.Equal("new@example.test", second.User.Extra["email"])
	s.Len(second.User.Federated[0].Protocols, 1)
}

func (s *federatedSuite) TestShadowNameIsNotALocalName() {
	require.True(s.T(), s.resources.CreateUser(domain.UserRecord{
		ID: "local-jane", Name: "jane", DomainID: "provider-domain", Enabled: true,
	}))

	result, err := s.signIn("jane", "jane@example.test")

	s.Require().NoError(err)
	local, found := s.resources.FindUser("provider-domain", "jane")
	s.Require().True(found)
	s.Equal("local-jane", local.ID)
	page, err := s.service.ListUsers(s.admin, app.UserListRequest{Filters: []app.ListFilter{
		federatedFilter("name", "jane"),
	}})
	s.Require().NoError(err)
	s.ElementsMatch([]string{"local-jane", result.User.ID}, federatedListIDs(page))
}

func (s *federatedSuite) TestSchemaThreeRemovesUnmappedRoles() {
	first, err := s.signIn("jane", "jane@example.test")
	s.Require().NoError(err)
	s.rules("3.0", `[{"remote": [{"type": "UserName"}], "local": [
		{"user": {"name": "{0}", "domain": {"id": "provider-domain"}}},
		{"projects": [{"name": "other", "domain": {"id": "provider-domain"},
			"roles": [{"name": "member"}]}]}
	]}]`)

	_, err = s.signIn("jane", "jane@example.test")

	s.Require().NoError(err)
	s.Equal(map[string][]string{"other": {app.MemberRoleID}}, s.projectRoles(first.User.ID))
}

func (s *federatedSuite) TestRejections() {
	for _, test := range []struct {
		name    string
		rules   string
		message string
		kind    error
	}{
		{"unmapped", `[{"remote": [{"type": "Absent"}], "local": [{"user": {"name": "{0}"}}]}]`,
			"Could not map any federated user properties to identity values. Check debug logs or the " +
				"mapping used for additional details.", app.ErrInvalidCredentials},
		{"anonymous", `[{"remote": [{"type": "UserName"}], "local": [{"group": {"id": "operators-id"}}]}]`,
			"Could not map user while setting ephemeral user identity. Either mapping rules must specify " +
				"user id/name or REMOTE_USER environment variable must be set.", app.ErrInvalidCredentials},
		{"group ID", `[{"remote": [{"type": "UserName"}], "local": [{"group": {"id": "gone"}}]}]`,
			"Group gone returned by mapping rules was not found in the backend.", app.ErrUnexpected},
		{"group domain", `[{"remote": [{"type": "UserName"}], "local": [
			{"group": {"name": "operators", "domain": {"name": "Gone"}}}]}]`,
			"Could not find domain: Gone.", app.ErrNotFound},
		{"role", `[{"remote": [{"type": "UserName"}], "local": [{"user": {"name": "{0}"}},
			{"projects": [{"name": "sandbox", "roles": [{"name": "gone"}]}]}]}]`,
			"Could not find role: gone.", app.ErrNotFound},
	} {
		s.rules("1.0", test.rules)

		_, err := s.signIn("jane", "jane@example.test")

		s.EqualError(err, test.message, test.name)
		s.ErrorIs(err, test.kind, test.name)
	}
	_, found := s.resources.FindProject("provider-domain", "sandbox")
	s.False(found)
}

func (s *federatedSuite) TestProviderChecks() {
	attribute := "Issuer"
	require.True(s.T(), s.resources.UpdateProtocol(domain.FederationProtocol{
		ID: "saml2", IdentityProviderID: "corp", MappingID: "rules", RemoteIDAttribute: &attribute,
	}))
	s.provider.RemoteIDs = []string{"trusted"}
	require.True(s.T(), s.resources.UpdateIdentityProvider(s.provider))

	_, missing := s.signIn("jane", "jane@example.test")
	_, foreign := s.service.AuthenticateFederatedUser("corp", "saml2", map[string]any{"Issuer": "other"})
	s.provider.Enabled = false
	require.True(s.T(), s.resources.UpdateIdentityProvider(s.provider))
	_, disabled := s.signIn("jane", "jane@example.test")

	assert.EqualError(s.T(), missing, "Could not find Identity Provider identifier in environment")
	assert.ErrorIs(s.T(), missing, app.ErrInvalidCredentials)
	assert.ErrorIs(s.T(), foreign, app.ErrForbidden)
	assert.EqualError(s.T(), disabled, "You are not authorized to perform the requested action.")
}

func (s *federatedSuite) TestExpiringMembershipFollowsAuthorizationTTL() {
	require.True(s.T(), s.resources.AddAssignment(domain.Assignment{
		RoleID: app.MemberRoleID, ActorKind: domain.ActorGroup, ActorID: "operators-id",
		TargetKind: domain.TargetProject, TargetID: "project-id",
	}))
	expired, err := s.signIn("jane", "jane@example.test")
	s.Require().NoError(err)
	userID := expired.User.ID
	groups, _, err := s.service.ListUserGroups(s.admin, userID, app.GroupFilter{}, "")
	s.Require().NoError(err)
	s.Empty(groups)

	s.provider.AuthorizationTTL = big.NewInt(60)
	require.True(s.T(), s.resources.UpdateIdentityProvider(s.provider))
	groups, _, err = s.service.ListUserGroups(s.admin, userID, app.GroupFilter{Names: []string{"other"}}, "")

	s.Require().NoError(err)
	s.Require().Len(groups, 1)
	s.Equal("operators-id", groups[0].ID)
	s.Require().NotNil(groups[0].MembershipExpiresAt)
	s.Equal(time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC), *groups[0].MembershipExpiresAt)
	s.NoError(s.service.CheckGroupMember(s.admin, "operators-id", userID))
	members, _, err := s.service.ListGroupUsers(s.admin, "operators-id", app.GroupUserFilter{}, "")
	s.Require().NoError(err)
	s.Empty(members)
	projects, _, err := s.service.ListUserProjects(s.admin, userID, app.ListFilters{}, "")
	s.Require().NoError(err)
	s.Len(projects, 2)
	s.Error(s.service.RemoveGroupMember(s.admin, "operators-id", userID))
}

func (s *federatedSuite) TestSignInRemovesUnassertedMemberships() {
	s.provider.AuthorizationTTL = big.NewInt(60)
	require.True(s.T(), s.resources.UpdateIdentityProvider(s.provider))
	first, err := s.signIn("jane", "jane@example.test")
	s.Require().NoError(err)
	s.rules("1.0", `[{"remote": [{"type": "UserName"}], "local": [{"user": {"name": "{0}"}}]}]`)

	_, err = s.signIn("jane", "jane@example.test")

	s.Require().NoError(err)
	s.Empty(s.resources.ListExpiringMemberships(first.User.ID))
}

func (s *federatedSuite) TestLocalUserMapping() {
	require.True(s.T(), s.resources.CreateUser(domain.UserRecord{
		ID: "local-jane", Name: "jane", DomainID: "provider-domain", Enabled: true,
	}))
	s.rules("1.0", `[{"remote": [{"type": "UserName"}], "local": [
		{"user": {"type": "local", "name": "{0}", "domain": {"name": "Provider"}}}]}]`)

	result, err := s.signIn("jane", "jane@example.test")
	_, unknown := s.signIn("john", "john@example.test")

	s.Require().NoError(err)
	s.Equal("local-jane", result.User.ID)
	s.ErrorIs(unknown, app.ErrInvalidCredentials)
}

func (s *federatedSuite) TestFederatedTokenRefusals() {
	_, unsupported := s.service.IssueFederatedToken("corp", "saml2", map[string]any{})

	s.EqualError(unsupported, "Attempted to authenticate with an unsupported method.")
}

func (s *federatedSuite) TestDeletingTheProtocolOrProviderDeletesShadowUsers() {
	for _, remove := range []func() bool{
		func() bool { return s.resources.DeleteProtocol("corp", "saml2") },
		func() bool { return s.resources.DeleteIdentityProvider("corp") },
	} {
		signedIn, err := s.signIn("jane", "jane@example.com")
		s.Require().NoError(err)
		userID := signedIn.User.ID

		s.Require().True(remove())

		_, found := s.resources.GetUser(userID)
		s.False(found)
		s.resources.CreateProtocol(domain.FederationProtocol{
			ID: "saml2", IdentityProviderID: "corp", MappingID: "rules",
		})
	}
}
