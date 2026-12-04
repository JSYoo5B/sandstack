package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identityAdminGroups(t *testing.T, env *Env) {
	admin := env.Admin()
	identity := admin.Identity()
	ctx := env.Ctx()
	password := env.Name("password")

	user, err := users.Create(ctx, identity, users.CreateOpts{
		Name: env.Name("member"), DomainID: "default", Password: password,
	}).Extract()
	require.NoError(t, err)
	env.Alias(user.ID, "group-member")
	env.Cleanup("user "+user.ID, func(ctx context.Context) error {
		return users.Delete(ctx, identity, user.ID).ExtractErr()
	})
	group, err := groups.Create(ctx, identity, groups.CreateOpts{
		Name: env.Name("group"), Extra: map[string]any{"team": "conformance"},
	}).Extract()
	require.NoError(t, err)
	env.Alias(group.ID, "group")
	env.Cleanup("group "+group.ID, func(ctx context.Context) error {
		return groups.Delete(ctx, identity, group.ID).ExtractErr()
	})
	assert.Equal(t, "default", group.DomainID)
	assert.Equal(t, "", group.Description)

	read, err := groups.Get(ctx, identity, group.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, group.Name, read.Name)
	description := "conformance group"
	updated, err := groups.Update(ctx, identity, group.ID, groups.UpdateOpts{Description: &description}).Extract()
	require.NoError(t, err)
	assert.Equal(t, description, updated.Description)
	pages, err := groups.List(identity, groups.ListOpts{DomainID: "default", Name: group.Name}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := groups.ExtractGroups(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, group.ID, listed[0].ID)
	_, err = groups.Create(ctx, identity, groups.CreateOpts{Name: group.Name}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	_, err = groups.Get(ctx, identity, env.Name("missing-group")).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	member, err := users.IsMemberOfGroup(ctx, identity, group.ID, user.ID).Extract()
	require.NoError(t, err)
	assert.False(t, member)
	require.NoError(t, users.AddToGroup(ctx, identity, group.ID, user.ID).ExtractErr())
	require.NoError(t, users.AddToGroup(ctx, identity, group.ID, user.ID).ExtractErr())
	member, err = users.IsMemberOfGroup(ctx, identity, group.ID, user.ID).Extract()
	require.NoError(t, err)
	assert.True(t, member)
	err = users.AddToGroup(ctx, identity, group.ID, env.Name("missing-user")).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	pages, err = users.ListInGroup(identity, group.ID, users.ListOpts{Name: user.Name}).AllPages(ctx)
	require.NoError(t, err)
	members, err := users.ExtractUsers(pages)
	require.NoError(t, err)
	require.Len(t, members, 1)
	assert.Equal(t, user.ID, members[0].ID)
	pages, err = users.ListGroups(identity, user.ID).AllPages(ctx)
	require.NoError(t, err)
	memberships, err := groups.ExtractGroups(pages)
	require.NoError(t, err)
	require.Len(t, memberships, 1)
	assert.Equal(t, group.ID, memberships[0].ID)

	require.NoError(t, roles.Assign(ctx, identity, admin.memberRoleID(t), roles.AssignOpts{
		UserID: user.ID, ProjectID: admin.ProjectID(),
	}).ExtractErr())
	var memberToken string
	env.Quietly(func() {
		provider, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
			IdentityEndpoint: admin.Credentials().Auth.IdentityEndpoint,
			UserID:           user.ID,
			Password:         password,
			Scope:            &gophercloud.AuthScope{ProjectID: admin.ProjectID()},
		})
		require.NoError(t, err)
		memberToken = provider.Token()
		require.NoError(t, tokens.Get(ctx, identity, memberToken).Err)
	})
	require.NoError(t, users.RemoveFromGroup(ctx, identity, group.ID, user.ID).ExtractErr())
	err = tokens.Get(ctx, identity, memberToken).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	member, err = users.IsMemberOfGroup(ctx, identity, group.ID, user.ID).Extract()
	require.NoError(t, err)
	assert.False(t, member)
	err = users.RemoveFromGroup(ctx, identity, group.ID, user.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	require.NoError(t, groups.Delete(ctx, identity, group.ID).ExtractErr())
	_, err = groups.Get(ctx, identity, group.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func (s *Session) memberRoleID(t *testing.T) string {
	t.Helper()
	var id string
	s.env.Quietly(func() {
		roles, err := tokens.Get(s.env.Ctx(), s.Identity(), s.Identity().Token()).ExtractRoles()
		require.NoError(t, err)
		for _, role := range roles {
			if role.Name == "member" {
				id = role.ID
			}
		}
	})
	require.NotEmpty(t, id, "the administrator holds the member role")
	return id
}
