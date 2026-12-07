package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identityAdminProjects(t *testing.T, env *Env) {
	identity := env.Admin().Identity()
	ctx := env.Ctx()
	enabled, disabled := true, false
	isolated := env.AdminDomain("projects")

	parent := createScenarioProject(t, env, projects.CreateOpts{
		Name: env.Name("parent"), DomainID: isolated.ID,
	}, "parent-project")
	child := createScenarioProject(t, env, projects.CreateOpts{
		Name: env.Name("child"), DomainID: isolated.ID, ParentID: parent.ID, Description: "child project",
	}, "child-project")
	assert.Equal(t, isolated.ID, child.DomainID)

	assert.ElementsMatch(t, []string{parent.ID, child.ID},
		listScenarioProjects(t, env, projects.ListOpts{DomainID: isolated.ID}))
	assert.Equal(t, []string{child.ID},
		listScenarioProjects(t, env, projects.ListOpts{DomainID: isolated.ID, ParentID: parent.ID}))
	assert.Equal(t, []string{parent.ID},
		listScenarioProjects(t, env, projects.ListOpts{DomainID: isolated.ID, Name: parent.Name}))
	assert.Empty(t, listScenarioProjects(t, env, projects.ListOpts{DomainID: isolated.ID, Enabled: &disabled}))
	assert.Equal(t, []string{isolated.ID},
		listScenarioProjects(t, env, projects.ListOpts{IsDomain: &enabled, Name: isolated.Name}))
	assert.Equal(t, []string{child.ID}, listScenarioProjects(t, env, projects.ListOpts{
		DomainID: isolated.ID, Filters: map[string]string{"name__iendswith": "CHILD"},
	}))
	_, err := identity.Get(ctx, identity.ServiceURL("projects")+"?parent_id=default", nil, nil)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	var parents struct {
		Project struct {
			Parents map[string]any `json:"parents"`
		} `json:"project"`
	}
	_, err = identity.Get(ctx, identity.ServiceURL("projects", child.ID)+"?parents_as_ids", &parents, nil)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{parent.ID: map[string]any{isolated.ID: nil}}, parents.Project.Parents)
	var subtree struct {
		Project struct {
			Subtree map[string]any `json:"subtree"`
		} `json:"project"`
	}
	_, err = identity.Get(ctx, identity.ServiceURL("projects", isolated.ID)+"?subtree_as_ids", &subtree, nil)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{parent.ID: map[string]any{child.ID: nil}}, subtree.Project.Subtree)
	_, err = identity.Get(ctx, identity.ServiceURL("projects", child.ID)+"?subtree_as_list&subtree_as_ids", nil, nil)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	description := "updated child"
	updated, err := projects.Update(ctx, identity, child.ID, projects.UpdateOpts{
		Description: &description, Extra: map[string]any{"team": "conformance"},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, description, updated.Description)
	assert.Equal(t, "conformance", updated.Extra["team"])
	_, err = projects.Update(ctx, identity, child.ID, projects.UpdateOpts{ParentID: isolated.ID}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = projects.Update(ctx, identity, parent.ID, projects.UpdateOpts{Enabled: &disabled}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = projects.Update(ctx, identity, parent.ID, projects.UpdateOpts{Name: child.Name}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)

	err = projects.Delete(ctx, identity, parent.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = projects.List(env.Primary().Identity(), projects.ListOpts{}).AllPages(ctx)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	require.NoError(t, projects.Delete(ctx, identity, child.ID).ExtractErr())
	require.NoError(t, projects.Delete(ctx, identity, parent.ID).ExtractErr())
	_, err = projects.Get(ctx, identity, parent.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func identityProjectTags(t *testing.T, env *Env) {
	identity := env.Admin().Identity()
	ctx := env.Ctx()
	isolated := env.AdminDomain("tags")
	tagged := createScenarioProject(t, env, projects.CreateOpts{
		Name: env.Name("tagged"), DomainID: isolated.ID, Tags: []string{"red", "blue"},
	}, "tagged-project")
	plain := createScenarioProject(t, env, projects.CreateOpts{
		Name: env.Name("plain"), DomainID: isolated.ID, Tags: []string{"red"},
	}, "plain-project")

	assert.Equal(t, []string{tagged.ID},
		listScenarioProjects(t, env, projects.ListOpts{DomainID: isolated.ID, Tags: "red,blue"}))
	assert.ElementsMatch(t, []string{tagged.ID, plain.ID},
		listScenarioProjects(t, env, projects.ListOpts{DomainID: isolated.ID, TagsAny: "blue,red"}))
	assert.Equal(t, []string{plain.ID},
		listScenarioProjects(t, env, projects.ListOpts{DomainID: isolated.ID, NotTags: "red,blue"}))
	assert.Empty(t, listScenarioProjects(t, env, projects.ListOpts{DomainID: isolated.ID, NotTagsAny: "red"}))

	_, err := projects.ModifyTags(ctx, identity, plain.ID, projects.ModifyTagsOpts{
		Tags: []string{"green", "orange"},
	}).Extract()
	require.NoError(t, err)
	tags, err := projects.ListTags(ctx, identity, plain.ID).Extract()
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"green", "orange"}, tags.Tags)

	tagURL := func(tag string) string { return identity.ServiceURL("projects", plain.ID, "tags", tag) }
	_, err = identity.Put(ctx, tagURL("yellow"), nil, nil, &gophercloud.RequestOpts{OkCodes: []int{201}})
	require.NoError(t, err)
	_, err = identity.Get(ctx, tagURL("yellow"), nil, &gophercloud.RequestOpts{OkCodes: []int{204}})
	require.NoError(t, err)
	_, err = identity.Put(ctx, tagURL("yellow"), nil, nil, &gophercloud.RequestOpts{OkCodes: []int{201}})
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	_, err = identity.Put(ctx, tagURL("a,b"), nil, nil, &gophercloud.RequestOpts{OkCodes: []int{201}})
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	_, err = identity.Delete(ctx, tagURL("green"), nil)
	require.NoError(t, err)
	_, err = identity.Get(ctx, tagURL("green"), nil, &gophercloud.RequestOpts{OkCodes: []int{204}})
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	tags, err = projects.ListTags(ctx, identity, plain.ID).Extract()
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"yellow", "orange"}, tags.Tags)

	require.NoError(t, projects.DeleteTags(ctx, identity, plain.ID).ExtractErr())
	read, err := projects.Get(ctx, identity, plain.ID).Extract()
	require.NoError(t, err)
	assert.Empty(t, read.Tags)
}

func createScenarioProject(t *testing.T, env *Env, opts projects.CreateOpts, label string) *projects.Project {
	t.Helper()
	identity := env.Admin().Identity()
	project, err := projects.Create(env.Ctx(), identity, opts).Extract()
	require.NoError(t, err)
	env.Alias(project.ID, label)
	env.Cleanup("project "+project.ID, func(ctx context.Context) error {
		err := projects.Delete(ctx, identity, project.ID).ExtractErr()
		if gophercloud.ResponseCodeIs(err, http.StatusNotFound) {
			return nil
		}
		return err
	})
	return project
}

func listScenarioProjects(t *testing.T, env *Env, opts projects.ListOpts) []string {
	t.Helper()
	pages, err := projects.List(env.Admin().Identity(), opts).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := projects.ExtractProjects(pages)
	require.NoError(t, err)
	ids := []string{}
	for _, project := range listed {
		ids = append(ids, project.ID)
	}
	return ids
}
