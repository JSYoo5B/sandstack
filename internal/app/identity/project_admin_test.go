package identity_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

type projectAdmin struct {
	service   *app.Service
	resources *store.Resources
	admin     string
	member    string
	fixture   domain.Fixture
}

func newProjectAdmin(t *testing.T) projectAdmin {
	t.Helper()
	fixture, credentials := testIdentity()
	resources := store.NewResources()
	service, err := app.New(app.Bootstrap{Fixture: fixture, FixturePassword: credentials.Password},
		time.Hour, time.Now, func() string { return "entropy" },
		resources, store.New(), store.NewApplicationCredentials(), nil)
	require.NoError(t, err)
	counter := 0
	service.WithResourceIDs(func() string {
		counter++
		return fmt.Sprintf("%032x", counter)
	})
	admin, err := service.IssueAdminToken(false)
	require.NoError(t, err)
	member, err := service.Authenticate(credentials)
	require.NoError(t, err)
	return projectAdmin{service: service, resources: resources, admin: admin.ID, member: member.ID, fixture: fixture}
}

func (p projectAdmin) create(t *testing.T, body map[string]any) domain.ProjectRecord {
	t.Helper()
	project, err := p.service.CreateProject(p.admin, map[string]any{"project": body})
	require.NoError(t, err)
	return project
}

func (p projectAdmin) list(t *testing.T, query map[string][]string, tags map[string]string) []string {
	t.Helper()
	projects, _, err := p.service.ListProjects(p.admin, app.ProjectListQuery{
		Filters: app.NewListFilters(query, app.ProjectListFilters...), Tags: tags,
	})
	require.NoError(t, err)
	return projectIDs(projects)
}

func TestListProjectsAppliesKeystoneFilters(t *testing.T) {
	admin := newProjectAdmin(t)
	alpha := admin.create(t, map[string]any{"name": "Alpha", "tags": []any{"red", "blue"}})
	beta := admin.create(t, map[string]any{"name": "beta", "enabled": false, "tags": []any{"red"}})
	child := admin.create(t, map[string]any{"name": "child", "parent_id": alpha.ID})
	area := admin.create(t, map[string]any{"name": "area", "is_domain": true})

	for name, test := range map[string]struct {
		query map[string][]string
		tags  map[string]string
		want  []string
	}{
		"name":                {query: map[string][]string{"name": {"Alpha"}}, want: []string{alpha.ID}},
		"repeated names":      {query: map[string][]string{"name": {"Alpha", "beta"}}, want: []string{}},
		"disabled":            {query: map[string][]string{"enabled": {"off"}}, want: []string{beta.ID}},
		"parent":              {query: map[string][]string{"parent_id": {alpha.ID}}, want: []string{child.ID}},
		"case-insensitive":    {query: map[string][]string{"name__icontains": {"ALP"}}, want: []string{alpha.ID}},
		"case-sensitive miss": {query: map[string][]string{"name__contains": {"ALP"}}, want: []string{}},
		"like wildcard":       {query: map[string][]string{"name__istartswith": {"b_t"}}, want: []string{beta.ID}},
		"all tags":            {tags: map[string]string{"tags": "red,blue"}, want: []string{alpha.ID}},
		"any tag":             {tags: map[string]string{"tags-any": "blue,red"}, want: []string{alpha.ID, beta.ID}},
		"unmatched tags":      {tags: map[string]string{"tags": "green"}, want: []string{}},
		"domains only": {
			query: map[string][]string{"is_domain": {"true"}, "name": {"area"}}, want: []string{area.ID},
		},
		"too long to match": {
			query: map[string][]string{"name__icontains": {string(make([]byte, 65))}}, want: []string{},
		},
		"not all tags": {
			query: map[string][]string{"name__contains": {"a"}},
			tags:  map[string]string{"not-tags": "red,blue"},
			want:  []string{app.AdminProjectID, beta.ID},
		},
		"not any tag": {
			tags: map[string]string{"not-tags-any": "blue"},
			want: []string{admin.fixture.Project.ID, app.AdminProjectID, beta.ID, child.ID},
		},
	} {
		t.Run(name, func(t *testing.T) {
			listed := admin.list(t, test.query, test.tags)

			assert.ElementsMatch(t, test.want, listed)
		})
	}
}

func TestListProjectsExcludesDomainsByDefault(t *testing.T) {
	admin := newProjectAdmin(t)

	listed := admin.list(t, nil, nil)

	assert.NotContains(t, listed, app.DefaultDomainID)
	assert.Contains(t, listed, app.AdminProjectID)
	_, _, err := admin.service.ListProjects(admin.member, app.ProjectListQuery{})
	assert.ErrorIs(t, err, app.ErrForbidden)
}

func TestGetProjectDetailExpandsHierarchy(t *testing.T) {
	admin := newProjectAdmin(t)
	root := admin.create(t, map[string]any{"name": "root"})
	middle := admin.create(t, map[string]any{"name": "middle", "parent_id": root.ID})
	leaf := admin.create(t, map[string]any{"name": "leaf", "parent_id": middle.ID})
	require.True(t, admin.resources.AddAssignment(domain.Assignment{
		RoleID: app.MemberRoleID, ActorKind: domain.ActorUser, ActorID: app.AdminUserID,
		TargetKind: domain.TargetProject, TargetID: root.ID,
	}))

	parents, parentsErr := admin.service.GetProjectDetail(admin.admin, leaf.ID, app.ProjectView{ParentsAsIDs: true})
	subtree, subtreeErr := admin.service.GetProjectDetail(admin.admin, root.ID, app.ProjectView{SubtreeAsIDs: true})
	listed, listedErr := admin.service.GetProjectDetail(admin.admin, leaf.ID, app.ProjectView{ParentsAsList: true})
	_, conflictErr := admin.service.GetProjectDetail(admin.admin, leaf.ID,
		app.ProjectView{SubtreeAsList: true, SubtreeAsIDs: true})
	_, missingErr := admin.service.GetProjectDetail(admin.admin, "missing",
		app.ProjectView{SubtreeAsList: true, SubtreeAsIDs: true})

	require.NoError(t, parentsErr)
	assert.Equal(t, map[string]any{middle.ID: map[string]any{root.ID: map[string]any{app.DefaultDomainID: nil}}},
		parents.ParentIDs)
	require.NoError(t, subtreeErr)
	assert.Equal(t, map[string]any{middle.ID: map[string]any{leaf.ID: nil}}, subtree.SubtreeIDs)
	require.NoError(t, listedErr)
	assert.Equal(t, []string{root.ID}, projectIDs(listed.Parents))
	assert.EqualError(t, conflictErr, "Cannot use subtree_as_list and subtree_as_ids query params at the same time.")
	assert.ErrorIs(t, missingErr, app.ErrNotFound)
}

func TestUpdateProjectFollowsKeystoneRules(t *testing.T) {
	admin := newProjectAdmin(t)
	parent := admin.create(t, map[string]any{"name": "parent"})
	child := admin.create(t, map[string]any{"name": "child", "parent_id": parent.ID})
	update := func(id string, body map[string]any) (domain.ProjectRecord, error) {
		return admin.service.UpdateProject(admin.admin, id, map[string]any{"project": body})
	}

	renamed, renameErr := update(child.ID, map[string]any{
		"name": " renamed ", "description": nil, "color": "blue", "enabled": nil,
	})
	_, disableParentErr := update(parent.ID, map[string]any{"enabled": false})
	_, disableChildErr := update(child.ID, map[string]any{"enabled": false})
	_, disableParentAgainErr := update(parent.ID, map[string]any{"enabled": false})
	_, enableChildErr := update(child.ID, map[string]any{"enabled": true})
	_, parentChangeErr := update(child.ID, map[string]any{"parent_id": app.DefaultDomainID})
	_, domainChangeErr := update(child.ID, map[string]any{"domain_id": "other"})
	_, isDomainErr := update(child.ID, map[string]any{"is_domain": true})
	_, idErr := update(child.ID, map[string]any{"id": "other"})
	_, conflictErr := update(child.ID, map[string]any{"name": "parent"})
	_, missingErr := update("missing", map[string]any{})
	_, memberErr := admin.service.UpdateProject(admin.member, child.ID, map[string]any{"project": map[string]any{}})

	require.NoError(t, renameErr)
	assert.Equal(t, "renamed", renamed.Name)
	assert.Nil(t, renamed.Description)
	assert.Equal(t, "blue", renamed.Extra["color"])
	assert.True(t, renamed.Enabled)
	assert.EqualError(t, disableParentErr,
		"Cannot disable project "+parent.ID+" since its subtree contains enabled projects.")
	assert.NoError(t, disableChildErr)
	assert.NoError(t, disableParentAgainErr)
	assert.EqualError(t, enableChildErr, "Cannot enable project "+child.ID+" since it has disabled parents")
	assert.EqualError(t, parentChangeErr, "Update of `parent_id` is not allowed.")
	assert.ErrorIs(t, parentChangeErr, app.ErrForbidden)
	assert.EqualError(t, domainChangeErr, "Cannot change Domain ID")
	assert.EqualError(t, isDomainErr, "Update of `is_domain` is not allowed.")
	assert.EqualError(t, idErr, "Cannot change ID")
	assert.ErrorIs(t, conflictErr, app.ErrConflict)
	assert.ErrorIs(t, missingErr, app.ErrNotFound)
	assert.ErrorIs(t, memberErr, app.ErrForbidden)
}

func TestImmutableProjectRefusesUpdatesAndTags(t *testing.T) {
	admin := newProjectAdmin(t)
	project := admin.create(t, map[string]any{"name": "locked", "options": map[string]any{"immutable": true}})
	accept := app.ProjectTagChecks{Tag: func() error { return nil }, List: func([]string) error { return nil }}

	_, updateErr := admin.service.UpdateProject(admin.admin, project.ID,
		map[string]any{"project": map[string]any{"name": "other"}})
	tagErr := admin.service.AddProjectTag(admin.admin, project.ID, "tag", accept)
	deleteErr := admin.service.DeleteProject(admin.admin, project.ID)
	unlocked, unlockErr := admin.service.UpdateProject(admin.admin, project.ID,
		map[string]any{"project": map[string]any{"options": map[string]any{"immutable": nil}}})

	assert.EqualError(t, updateErr, "Unable to update immutable project resource: `"+project.ID+
		". Set resource option \"immutable\" to false first.")
	assert.EqualError(t, tagErr, "Cannot create project tags for "+project.ID+
		", project is immutable. Set \"immutable\" option to false before creating project tags.")
	assert.ErrorIs(t, deleteErr, app.ErrForbidden)
	require.NoError(t, unlockErr)
	assert.False(t, unlocked.Immutable())
}

func TestProjectTagsLifecycle(t *testing.T) {
	admin := newProjectAdmin(t)
	project := admin.create(t, map[string]any{"name": "tagged"})
	accept := app.ProjectTagChecks{Tag: func() error { return nil }, List: func([]string) error { return nil }}
	refused := errors.New("refused")

	replaced, replaceErr := admin.service.ReplaceProjectTags(admin.admin, project.ID, func() error { return nil },
		[]string{" one ", "two"})
	addErr := admin.service.AddProjectTag(admin.admin, project.ID, "three", accept)
	getErr := admin.service.GetProjectTag(admin.admin, project.ID, "three")
	removeErr := admin.service.RemoveProjectTag(admin.admin, project.ID, "two")
	missingTagErr := admin.service.GetProjectTag(admin.admin, project.ID, "two")
	listed, listErr := admin.service.ListProjectTags(admin.admin, project.ID)
	checkErr := admin.service.AddProjectTag(admin.admin, "missing", "x",
		app.ProjectTagChecks{Tag: func() error { return refused }})
	clearErr := admin.service.ClearProjectTags(admin.admin, project.ID)
	cleared, _ := admin.service.ListProjectTags(admin.admin, project.ID)
	memberErr := admin.service.AddProjectTag(admin.member, project.ID, "x", accept)

	require.NoError(t, replaceErr)
	assert.Equal(t, []string{"one", "two"}, replaced)
	assert.NoError(t, addErr)
	assert.NoError(t, getErr)
	assert.NoError(t, removeErr)
	assert.EqualError(t, missingTagErr, "Could not find project tag: two.")
	require.NoError(t, listErr)
	assert.Equal(t, []string{"one", "three"}, listed)
	assert.ErrorIs(t, checkErr, refused)
	assert.NoError(t, clearErr)
	assert.Empty(t, cleared)
	assert.ErrorIs(t, memberErr, app.ErrForbidden)
}

func TestDeleteProjectRefusesChildrenAndEnabledDomains(t *testing.T) {
	admin := newProjectAdmin(t)
	parent := admin.create(t, map[string]any{"name": "parent"})
	admin.create(t, map[string]any{"name": "child", "parent_id": parent.ID})
	area := admin.create(t, map[string]any{"name": "area", "is_domain": true})

	childrenErr := admin.service.DeleteProject(admin.admin, parent.ID)
	domainErr := admin.service.DeleteProject(admin.admin, area.ID)

	assert.EqualError(t, childrenErr, "Cannot delete the project "+parent.ID+" since it is not a leaf in the "+
		"hierarchy. Use the cascade option if you want to delete a whole subtree.")
	assert.Equal(t, app.ValidationError{Message: "cannot delete an enabled project acting as a domain. " +
		"Please disable the project " + area.ID + " first."}, domainErr)
	_, err := admin.service.UpdateProject(admin.admin, area.ID,
		map[string]any{"project": map[string]any{"enabled": false}})
	require.NoError(t, err)
	assert.NoError(t, admin.service.DeleteProject(admin.admin, area.ID))
}

func TestDiscoveredProjectsIncludeGroupAndInheritedAssignments(t *testing.T) {
	admin := newProjectAdmin(t)
	viaGroup := admin.create(t, map[string]any{"name": "via-group"})
	area := admin.create(t, map[string]any{"name": "area", "is_domain": true})
	inherited := admin.create(t, map[string]any{"name": "inherited", "domain_id": area.ID})
	group := domain.GroupRecord{ID: "group-id", Name: "group", DomainID: app.DefaultDomainID}
	require.True(t, admin.resources.CreateGroup(group))
	require.True(t, admin.resources.AddGroupMember(group.ID, admin.fixture.User.ID))
	require.True(t, admin.resources.AddAssignment(domain.Assignment{
		RoleID: app.ReaderRoleID, ActorKind: domain.ActorGroup, ActorID: group.ID,
		TargetKind: domain.TargetProject, TargetID: viaGroup.ID,
	}))
	require.True(t, admin.resources.AddAssignment(domain.Assignment{
		RoleID: app.ReaderRoleID, ActorKind: domain.ActorUser, ActorID: admin.fixture.User.ID,
		TargetKind: domain.TargetDomain, TargetID: area.ID, Inherited: true,
	}))

	discovered, discoverErr := admin.service.ListTokenProjects(admin.member)
	listed, _, listErr := admin.service.ListUserProjects(admin.admin, admin.fixture.User.ID,
		app.NewListFilters(map[string][]string{"name__startswith": {"in"}}, app.UserProjectListFilters...), "")

	require.NoError(t, discoverErr)
	assert.ElementsMatch(t, []string{admin.fixture.Project.ID, viaGroup.ID, inherited.ID}, projectIDs(discovered))
	require.NoError(t, listErr)
	assert.Equal(t, []string{inherited.ID}, projectIDs(listed))
}
