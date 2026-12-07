package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identityAdminUsers(t *testing.T, env *Env) {
	admin := env.Admin()
	identity := admin.Identity()
	ctx := env.Ctx()
	password := env.Name("password")

	user, err := users.Create(ctx, identity, users.CreateOpts{
		Name: env.Name("user"), DomainID: "default", Password: password, Description: "conformance user",
		Extra:   map[string]any{"team": "conformance"},
		Options: map[users.Option]any{users.IgnorePasswordExpiry: true},
	}).Extract()
	require.NoError(t, err)
	env.Alias(user.ID, "managed-user")
	env.Cleanup("user "+user.ID, func(ctx context.Context) error {
		return users.Delete(ctx, identity, user.ID).ExtractErr()
	})
	assert.Equal(t, "conformance", user.Extra["team"])
	require.NoError(t, roles.Assign(ctx, identity, admin.memberRoleID(t), roles.AssignOpts{
		UserID: user.ID, ProjectID: admin.ProjectID(),
	}).ExtractErr())
	login := func(secret string) (string, error) {
		var token string
		var loginErr error
		env.Quietly(func() {
			provider, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
				IdentityEndpoint: admin.Credentials().Auth.IdentityEndpoint,
				UserID:           user.ID,
				Password:         secret,
				Scope:            &gophercloud.AuthScope{ProjectID: admin.ProjectID()},
			})
			if err != nil {
				loginErr = err
				return
			}
			token = provider.Token()
		})
		return token, loginErr
	}
	listNames := func(opts users.ListOpts) []string {
		pages, err := users.List(identity, opts).AllPages(ctx)
		require.NoError(t, err)
		listed, err := users.ExtractUsers(pages)
		require.NoError(t, err)
		names := []string{}
		for _, item := range listed {
			names = append(names, item.Name)
		}
		return names
	}

	read, err := users.Get(ctx, identity, user.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, user.Name, read.Name)
	assert.Equal(t, []string{user.Name}, listNames(users.ListOpts{DomainID: "default", Name: user.Name}))
	_, err = users.Create(ctx, identity, users.CreateOpts{Name: user.Name, DomainID: "default"}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)

	token, err := login(password)
	require.NoError(t, err)
	disabled := false
	description := "updated"
	updated, err := users.Update(ctx, identity, user.ID, users.UpdateOpts{
		Enabled: &disabled, Description: &description, Extra: map[string]any{"tier": "gold"},
		Options: map[users.Option]any{users.IgnorePasswordExpiry: nil, users.Option("lock_password"): true},
	}).Extract()
	require.NoError(t, err)
	assert.False(t, updated.Enabled)
	err = tokens.Get(ctx, identity, token).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	assert.Equal(t, []string{user.Name}, listNames(users.ListOpts{
		Name: user.Name, Enabled: &disabled,
	}))
	enabled := true
	_, err = users.Update(ctx, identity, user.ID, users.UpdateOpts{Enabled: &enabled}).Extract()
	require.NoError(t, err)
	err = tokens.Get(ctx, identity, token).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	err = users.ChangePassword(ctx, identity, user.ID, users.ChangePasswordOpts{
		OriginalPassword: password, Password: env.Name("self-service"),
	}).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	reset := env.Name("reset")
	_, err = users.Update(ctx, identity, user.ID, users.UpdateOpts{
		Password: reset, Options: map[users.Option]any{users.Option("lock_password"): nil},
	}).Extract()
	require.NoError(t, err)
	_, err = login(password)
	assert.Error(t, err)
	token, err = login(reset)
	require.NoError(t, err)
	assert.Equal(t, []string{user.Name}, listNames(users.ListOpts{
		Name: user.Name, PasswordExpiresAt: "lt:2999-01-01T00:00:00Z",
	}))
	changed := env.Name("changed")
	err = users.ChangePassword(ctx, identity, user.ID, users.ChangePasswordOpts{
		OriginalPassword: reset, Password: changed,
	}).ExtractErr()
	require.NoError(t, err)
	err = tokens.Get(ctx, identity, token).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	token, err = login(changed)
	require.NoError(t, err)
	_, err = identity.Delete(ctx, identity.ServiceURL("users", user.ID, "tokens"), nil)
	require.NoError(t, err)
	err = tokens.Get(ctx, identity, token).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	require.NoError(t, users.Delete(ctx, identity, user.ID).ExtractErr())
	_, err = users.Get(ctx, identity, user.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}
