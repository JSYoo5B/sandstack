package identity_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

const (
	tenantDomainID  = "0f1e2d3c4b5a69788796a5b4c3d2e1f0"
	tenantProjectID = "tenant-project-id"
	tenantUserID    = "tenant-user-id"
	tenantPassword  = "tenant-password"
)

type DomainSuite struct {
	suite.Suite
	resources *store.Resources
	service   *app.Service
	admin     string
}

func TestDomainSuite(t *testing.T) {
	suite.Run(t, new(DomainSuite))
}

func (s *DomainSuite) SetupTest() {
	fixture, credentials := testIdentity()
	fixture.User.Domain = domain.Domain{ID: app.DefaultDomainID, Name: app.DefaultDomainName}
	fixture.Project.Domain = fixture.User.Domain
	s.resources = store.NewResources()
	service, err := app.New(app.Bootstrap{Fixture: fixture, FixturePassword: credentials.Password},
		time.Hour, time.Now, func() string { return "entropy" }, s.resources, store.New(),
		store.NewApplicationCredentials(), nil)
	s.Require().NoError(err)
	service.WithResourceIDs(idSequence(generatedIDs(64)...))
	s.service = service.WithCredentials(store.NewCredentials(), idSequence("ec2-access", "ec2-secret"))
	admin, err := s.service.IssueAdminToken(false)
	s.Require().NoError(err)
	s.admin = admin.ID
}

func generatedIDs(count int) []string {
	ids := make([]string, count)
	for i := range ids {
		ids[i] = "generated-" + string(rune('a'+i%26)) + string(rune('a'+i/26))
	}
	return ids
}

func (s *DomainSuite) createDomain(body map[string]any) (domain.DomainRecord, error) {
	return s.service.CreateDomain(s.admin, map[string]any{"domain": body})
}

func (s *DomainSuite) tenant() domain.DomainRecord {
	s.T().Helper()
	created, err := s.createDomain(map[string]any{"name": "tenant", "explicit_domain_id": tenantDomainID})
	s.Require().NoError(err)
	s.service.WithResourceIDs(idSequence(tenantProjectID, tenantUserID))
	project, err := s.service.CreateProject(s.admin, map[string]any{"project": map[string]any{
		"name": "tenant-project", "domain_id": tenantDomainID,
	}})
	s.Require().NoError(err)
	user, err := s.service.CreateUser(s.admin, map[string]any{"user": map[string]any{
		"name": "tenant-user", "domain_id": tenantDomainID, "password": tenantPassword,
	}})
	s.Require().NoError(err)
	s.Require().NoError(s.service.CreateProjectUserGrant(s.admin, app.ProjectUserGrant{
		ProjectID: project.ID, UserID: user.ID, RoleID: app.MemberRoleID,
	}))
	return created
}

func (s *DomainSuite) tenantToken() string {
	s.T().Helper()
	token, err := s.service.Authenticate(domain.Credentials{
		User:     domain.Selector{ID: tenantUserID},
		Scope:    projectScope(domain.Selector{ID: tenantProjectID}),
		Password: tenantPassword,
	})
	s.Require().NoError(err)
	return token.ID
}

func (s *DomainSuite) disable(domainID string) {
	s.T().Helper()
	_, err := s.service.UpdateDomain(s.admin, domainID, map[string]any{"domain": map[string]any{"enabled": false}})
	s.Require().NoError(err)
}

func (s *DomainSuite) TestCreateAppliesKeystoneDefaults() {
	s.service.WithResourceIDs(idSequence("created-domain-id"))

	created, err := s.createDomain(map[string]any{"name": "  spaced  ", "custom-key": "kept", "id": "ignored"})

	s.Require().NoError(err)
	s.Equal("created-domain-id", created.ID)
	s.Equal("spaced", created.Name)
	s.Require().NotNil(created.Description)
	s.Empty(*created.Description)
	s.True(created.Enabled)
	s.Empty(created.Tags)
	s.Empty(created.Options)
	s.Equal(domain.Attributes{"custom_key": "kept"}, created.Extra)
}

func (s *DomainSuite) TestCreateKeepsExplicitIDTagsOptionsAndNullDescription() {
	created, err := s.createDomain(map[string]any{
		"name": "explicit", "explicit_domain_id": tenantDomainID, "description": nil, "enabled": false,
		"tags": []any{"a", "b"}, "options": map[string]any{"immutable": true},
	})

	s.Require().NoError(err)
	s.Equal(tenantDomainID, created.ID)
	s.Nil(created.Description)
	s.False(created.Enabled)
	s.Equal([]string{"a", "b"}, created.Tags)
	s.True(created.Immutable())
}

func (s *DomainSuite) TestCreateRejectsInvalidIDsDuplicatesAndTheFederatedName() {
	_, err := s.createDomain(map[string]any{"name": "first", "explicit_domain_id": tenantDomainID})
	s.Require().NoError(err)

	_, invalid := s.createDomain(map[string]any{"name": "dashed", "explicit_domain_id": "default"})
	_, upper := s.createDomain(map[string]any{"name": "upper", "explicit_domain_id": "0F1E2D3C4B5A69788796A5B4C3D2E1F0"})
	_, sameName := s.createDomain(map[string]any{"name": "Default"})
	_, sameID := s.createDomain(map[string]any{"name": "other", "explicit_domain_id": tenantDomainID})
	_, federated := s.createDomain(map[string]any{"name": "FEDERATED"})

	s.EqualError(invalid, "Domain ID does not conform to required UUID format.")
	s.ErrorIs(invalid, app.ErrValidation)
	s.ErrorIs(upper, app.ErrValidation)
	s.EqualError(sameName, "Conflict occurred attempting to store project - it is not permitted to have two "+
		"projects acting as domains with the same name: Default.")
	s.EqualError(sameID, "Conflict occurred attempting to store project - it is not permitted to have two "+
		"projects acting as domains with the same name: other.")
	s.ErrorIs(federated, app.ErrUnexpected)
}

func (s *DomainSuite) TestMembersCannotManageDomains() {
	s.tenant()
	member := s.tenantToken()

	_, createErr := s.service.CreateDomain(member, map[string]any{"domain": map[string]any{"name": "x"}})
	_, updateErr := s.service.UpdateDomain(member, "missing", map[string]any{"domain": map[string]any{"name": "x"}})
	deleteErr := s.service.DeleteDomain(member, "missing")
	_, _, listErr := s.service.ListDomains(member, app.DomainFilter{}, app.PageRequest{})

	s.EqualError(createErr, "You are not authorized to perform the requested action: identity:create_domain.")
	s.EqualError(updateErr, "You are not authorized to perform the requested action: identity:update_domain.")
	s.EqualError(deleteErr, "You are not authorized to perform the requested action: identity:delete_domain.")
	s.EqualError(listErr, "You are not authorized to perform the requested action: identity:list_domains.")
}

func (s *DomainSuite) TestUpdateMergesAttributes() {
	created, err := s.createDomain(map[string]any{
		"name": "before", "tags": []any{"old"}, "custom": "kept", "options": map[string]any{"immutable": false},
	})
	s.Require().NoError(err)

	updated, err := s.service.UpdateDomain(s.admin, created.ID, map[string]any{"domain": map[string]any{
		"name": " after ", "description": "described", "enabled": nil, "tags": []any{"new"},
		"extra": "added", "domain_id": "ignored", "options": map[string]any{"immutable": nil},
	}})

	s.Require().NoError(err)
	s.Equal("after", updated.Name)
	s.Require().NotNil(updated.Description)
	s.Equal("described", *updated.Description)
	s.True(updated.Enabled)
	s.Equal([]string{"new"}, updated.Tags)
	s.Empty(updated.Options)
	s.Equal(domain.Attributes{"custom": "kept", "extra": "added"}, updated.Extra)
}

func (s *DomainSuite) TestUpdateRejectsUnknownDuplicateAndFederatedNames() {
	created, err := s.createDomain(map[string]any{"name": "renamed"})
	s.Require().NoError(err)

	_, missing := s.service.UpdateDomain(s.admin, "missing", map[string]any{"domain": map[string]any{"name": "x"}})
	_, project := s.service.UpdateDomain(s.admin, app.AdminProjectID, map[string]any{"domain": map[string]any{
		"name": "x",
	}})
	_, duplicate := s.service.UpdateDomain(s.admin, created.ID, map[string]any{"domain": map[string]any{
		"name": "Default",
	}})
	_, federated := s.service.UpdateDomain(s.admin, created.ID, map[string]any{"domain": map[string]any{
		"name": "Federated",
	}})

	s.EqualError(missing, "Could not find domain: missing.")
	s.EqualError(project, "Could not find domain: "+app.AdminProjectID+".")
	s.EqualError(duplicate, "Conflict occurred attempting to store project - it is not permitted to have two "+
		"projects acting as domains with the same name: Default.")
	s.ErrorIs(federated, app.ErrUnexpected)
}

func (s *DomainSuite) TestImmutableDomainsOnlyAcceptUnsettingImmutable() {
	created, err := s.createDomain(map[string]any{"name": "locked", "options": map[string]any{"immutable": true}})
	s.Require().NoError(err)
	message := "Unable to update immutable domain resource: `" + created.ID +
		". Set resource option \"immutable\" to false first."

	_, renamed := s.service.UpdateDomain(s.admin, created.ID, map[string]any{"domain": map[string]any{
		"name": "x",
	}})
	_, combined := s.service.UpdateDomain(s.admin, created.ID, map[string]any{"domain": map[string]any{
		"name": "x", "options": map[string]any{"immutable": false},
	}})
	deleteErr := s.service.DeleteDomain(s.admin, created.ID)
	unlocked, unlockErr := s.service.UpdateDomain(s.admin, created.ID, map[string]any{"domain": map[string]any{
		"enabled": nil, "options": map[string]any{"immutable": false},
	}})

	s.EqualError(renamed, message)
	s.ErrorIs(renamed, app.ErrForbidden)
	s.EqualError(combined, message)
	s.EqualError(deleteErr, "Unable to delete immutable domain resource: `"+created.ID+
		". Set resource option \"immutable\" to false first.")
	s.Require().NoError(unlockErr)
	s.Equal(domain.Attributes{"immutable": false}, unlocked.Options)
}

func (s *DomainSuite) TestDisablingADomainInvalidatesItsTokensUntilEnabled() {
	s.tenant()
	token := s.tenantToken()

	s.disable(tenantDomainID)
	disabled := s.service.Validate(token)
	_, authErr := s.service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: tenantUserID}, Password: tenantPassword,
	})
	_, err := s.service.UpdateDomain(s.admin, tenantDomainID, map[string]any{"domain": map[string]any{
		"enabled": true,
	}})
	s.Require().NoError(err)

	s.ErrorIs(disabled, app.ErrInvalidToken)
	s.ErrorIs(authErr, app.ErrInvalidCredentials)
	s.NoError(s.service.Validate(token))
}

func (s *DomainSuite) TestListFiltersAndSortsDomains() {
	for _, name := range []string{"Alpha", "beta"} {
		_, err := s.createDomain(map[string]any{"name": name})
		s.Require().NoError(err)
	}
	s.tenant()
	s.disable(tenantDomainID)

	all, _, allErr := s.service.ListDomains(s.admin, app.DomainFilter{}, app.PageRequest{})
	named, _, _ := s.service.ListDomains(s.admin, app.DomainFilter{Names: []string{"beta"}}, app.PageRequest{})
	disabled, _, _ := s.service.ListDomains(s.admin, app.DomainFilter{Enabled: []string{"false"}}, app.PageRequest{})
	enabled, _, _ := s.service.ListDomains(s.admin, app.DomainFilter{Enabled: []string{"yes"}}, app.PageRequest{})
	matched, _, _ := s.service.ListDomains(s.admin, app.DomainFilter{NameMatches: []app.DomainNameMatch{
		{Comparator: "contains", Value: "A", CaseSensitive: false},
	}}, app.PageRequest{})
	exact, _, _ := s.service.ListDomains(s.admin, app.DomainFilter{NameMatches: []app.DomainNameMatch{
		{Comparator: "startswith", Value: "A", CaseSensitive: true},
	}}, app.PageRequest{})

	s.Require().NoError(allErr)
	s.Equal([]string{"tenant", "Default", "Alpha", "beta"}, domainNames(all))
	s.Equal([]string{"beta"}, domainNames(named))
	s.Equal([]string{"tenant"}, domainNames(disabled))
	s.ElementsMatch([]string{"Alpha", "Default", "beta"}, domainNames(enabled))
	s.Equal([]string{"tenant", "Default", "Alpha", "beta"}, domainNames(matched))
	s.Equal([]string{"Alpha"}, domainNames(exact))
}

func domainNames(domains []domain.DomainRecord) []string {
	names := make([]string, 0, len(domains))
	for _, record := range domains {
		names = append(names, record.Name)
	}
	return names
}

func (s *DomainSuite) TestDomainReadersListOnlyTheirDomain() {
	s.tenant()
	s.Require().True(s.resources.AddAssignment(domain.Assignment{
		RoleID: app.ReaderRoleID, ActorKind: domain.ActorUser, ActorID: tenantUserID,
		TargetKind: domain.TargetDomain, TargetID: tenantDomainID,
	}))
	token, err := s.service.Authenticate(domain.Credentials{
		User:     domain.Selector{ID: tenantUserID},
		Scope:    domain.Scope{Domain: domain.Selector{ID: tenantDomainID}},
		Password: tenantPassword,
	})
	s.Require().NoError(err)

	listed, _, listErr := s.service.ListDomains(token.ID, app.DomainFilter{}, app.PageRequest{})
	discovered, discoverErr := s.service.ListTokenDomains(token.ID)

	s.Require().NoError(listErr)
	s.Equal([]string{tenantDomainID}, domainIDs(listed))
	s.Require().NoError(discoverErr)
	s.Equal([]string{tenantDomainID}, domainIDs(discovered))
}

func domainIDs(domains []domain.DomainRecord) []string {
	ids := make([]string, 0, len(domains))
	for _, record := range domains {
		ids = append(ids, record.ID)
	}
	return ids
}

func (s *DomainSuite) TestAuthDomainsIncludeGroupGrantsAndDisabledDomains() {
	s.tenant()
	_, err := s.createDomain(map[string]any{"name": "second", "explicit_domain_id": "00000000000000000000000000000001"})
	s.Require().NoError(err)
	s.Require().True(s.resources.CreateGroup(domain.GroupRecord{ID: "group-id", Name: "g", DomainID: "default"}))
	s.Require().True(s.resources.AddGroupMember("group-id", tenantUserID))
	for _, assignment := range []domain.Assignment{
		{RoleID: app.MemberRoleID, ActorKind: domain.ActorGroup, ActorID: "group-id",
			TargetKind: domain.TargetDomain, TargetID: tenantDomainID},
		{RoleID: app.ReaderRoleID, ActorKind: domain.ActorUser, ActorID: tenantUserID,
			TargetKind: domain.TargetDomain, TargetID: "00000000000000000000000000000001"},
		{RoleID: app.ReaderRoleID, ActorKind: domain.ActorUser, ActorID: tenantUserID,
			TargetKind: domain.TargetDomain, TargetID: "default", Inherited: true},
	} {
		s.Require().True(s.resources.AddAssignment(assignment))
	}
	token := s.tenantToken()
	s.disable("00000000000000000000000000000001")

	discovered, err := s.service.ListTokenDomains(token)

	s.Require().NoError(err)
	s.Equal([]string{"00000000000000000000000000000001", tenantDomainID}, domainIDs(discovered))
}

func (s *DomainSuite) TestDeleteRequiresADisabledDomain() {
	s.tenant()

	enabled := s.service.DeleteDomain(s.admin, tenantDomainID)
	missing := s.service.DeleteDomain(s.admin, "missing")

	s.EqualError(enabled, "Cannot delete a domain that is enabled, please disable it first.")
	s.ErrorIs(enabled, app.ErrForbidden)
	s.EqualError(missing, "Could not find domain: missing.")
	_, found := s.resources.GetDomain(tenantDomainID)
	s.True(found)
}

func (s *DomainSuite) TestDeleteCascadesToDomainContents() {
	s.tenant()
	token := s.tenantToken()
	projectID := tenantProjectID
	_, err := s.service.CreateEC2Credential(token, tenantUserID, &projectID)
	s.Require().NoError(err)
	s.Require().True(s.resources.CreateGroup(domain.GroupRecord{ID: "tenant-group", Name: "g", DomainID: tenantDomainID}))
	s.Require().True(s.resources.CreateRole(domain.RoleRecord{ID: "tenant-role", Name: "r", DomainID: tenantDomainID}))
	systemGrant := domain.Assignment{
		RoleID: app.ReaderRoleID, ActorKind: domain.ActorGroup, ActorID: "tenant-group",
		TargetKind: domain.TargetSystem, TargetID: domain.SystemAll,
	}
	outsiderGrant := domain.Assignment{
		RoleID: app.MemberRoleID, ActorKind: domain.ActorUser, ActorID: app.AdminUserID,
		TargetKind: domain.TargetProject, TargetID: tenantProjectID,
	}
	s.Require().True(s.resources.AddAssignment(systemGrant))
	s.Require().True(s.resources.AddAssignment(outsiderGrant))
	s.disable(tenantDomainID)

	err = s.service.DeleteDomain(s.admin, tenantDomainID)

	s.Require().NoError(err)
	_, domainFound := s.resources.GetDomain(tenantDomainID)
	_, projectFound := s.resources.GetProject(tenantProjectID)
	_, userFound := s.resources.GetUser(tenantUserID)
	_, groupFound := s.resources.GetGroup("tenant-group")
	_, roleFound := s.resources.GetRole("tenant-role")
	s.False(domainFound)
	s.False(projectFound)
	s.False(userFound)
	s.False(groupFound)
	s.True(roleFound)
	s.False(s.resources.HasAssignment(systemGrant))
	s.False(s.resources.HasAssignment(outsiderGrant))
	s.ErrorIs(s.service.Validate(token), app.ErrInvalidToken)
	credentials, _, err := s.service.ListCredentials(s.admin, domain.CredentialFilter{}, "")
	s.Require().NoError(err)
	s.Empty(credentials)
	_, recreated := s.createDomain(map[string]any{"name": "tenant", "explicit_domain_id": tenantDomainID})
	s.NoError(recreated)
}

func (s *DomainSuite) TestSubjectTokensReportMissingResourcesBeforeRevocation() {
	s.tenant()
	projectToken := s.tenantToken()
	s.Require().NoError(s.service.CreateProjectUserGrant(s.admin, app.ProjectUserGrant{
		ProjectID: app.AdminProjectID, UserID: tenantUserID, RoleID: app.MemberRoleID,
	}))
	userToken, err := s.service.Authenticate(domain.Credentials{
		User:     domain.Selector{ID: tenantUserID},
		Scope:    projectScope(domain.Selector{ID: app.AdminProjectID}),
		Password: tenantPassword,
	})
	s.Require().NoError(err)
	s.disable(tenantDomainID)
	s.Require().NoError(s.service.DeleteDomain(s.admin, tenantDomainID))

	_, projectErr := getToken(s.service, s.admin, projectToken, false)
	_, userErr := getToken(s.service, s.admin, userToken.ID, false)

	s.EqualError(projectErr, "Could not find project: "+tenantProjectID+".")
	s.EqualError(userErr, "Could not find user: "+tenantUserID+".")
}

func (s *DomainSuite) TestDeleteThroughDomainsRouteRemovesOnlyDisabledLeafProjects() {
	parent := domain.ProjectRecord{ID: "parent-id", Name: "parent", DomainID: "default", ParentID: "default"}
	s.Require().True(s.resources.CreateProject(parent))
	s.Require().True(s.resources.CreateProject(domain.ProjectRecord{
		ID: "child-id", Name: "child", DomainID: "default", ParentID: parent.ID,
	}))

	enabledAdmin := s.service.DeleteDomain(s.admin, app.AdminProjectID)
	branch := s.service.DeleteDomain(s.admin, parent.ID)
	leaf := s.service.DeleteDomain(s.admin, "child-id")

	s.EqualError(enabledAdmin, "Cannot delete a domain that is enabled, please disable it first.")
	s.EqualError(branch, "Cannot delete the project parent-id since it is not a leaf in the hierarchy. "+
		"Use the cascade option if you want to delete a whole subtree.")
	s.NoError(leaf)
	_, childFound := s.resources.GetProject("child-id")
	_, parentFound := s.resources.GetProject(parent.ID)
	s.False(childFound)
	s.True(parentFound)
}

func (s *DomainSuite) TestDomainFilterIgnoresUnknownComparators() {
	listed, _, err := s.service.ListDomains(s.admin, app.DomainFilter{NameMatches: []app.DomainNameMatch{
		{Comparator: "equals", Value: "nothing", CaseSensitive: true},
	}}, app.PageRequest{})

	s.Require().NoError(err)
	s.Equal([]string{app.DefaultDomainID}, domainIDs(listed))
}
