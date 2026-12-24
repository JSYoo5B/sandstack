package conformance

import (
	"bytes"
	"context"
	"encoding/hex"
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	volumequotas "github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/quotasets"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	computequotas "github.com/gophercloud/gophercloud/v2/openstack/compute/v2/quotasets"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	networkquotas "github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var tenantIdentity = identity{label: "tenant", alias: "tenant"}

func flowIdentityLife(t *testing.T, env *Env) {
	admin := env.Admin()
	keystone := admin.Identity()
	ctx := env.Ctx()
	project := env.AdminProject("tenant")
	password := hex.EncodeToString(randomBytes(16))
	user, err := users.Create(ctx, keystone, users.CreateOpts{
		Name: env.Name("tenant-user"), DomainID: "default", Password: password,
	}).Extract()
	require.NoError(t, err)
	env.Alias(user.ID, "tenant-user")
	env.Cleanup("user "+user.ID, func(ctx context.Context) error {
		return users.Delete(ctx, keystone, user.ID).ExtractErr()
	})
	require.NoError(t, roles.Assign(ctx, keystone, admin.memberRoleID(t), roles.AssignOpts{
		UserID: user.ID, ProjectID: project.ID,
	}).ExtractErr())

	one := 1
	_, err = computequotas.Update(ctx, admin.Compute(), project.ID, computequotas.UpdateOpts{Instances: &one}).Extract()
	require.NoError(t, err)
	_, err = networkquotas.Update(ctx, admin.Network(), project.ID, networkquotas.UpdateOpts{Network: &one}).Extract()
	require.NoError(t, err)
	_, err = volumequotas.Update(ctx, admin.Volume(), project.ID, volumequotas.UpdateOpts{Volumes: &one}).Extract()
	require.NoError(t, err)

	login := env.target.primary
	login.Auth = gophercloud.AuthOptions{
		IdentityEndpoint: login.Auth.IdentityEndpoint, UserID: user.ID, Password: password,
		Scope: &gophercloud.AuthScope{ProjectID: project.ID},
	}
	owner := env.session(login, tenantIdentity)
	credential, err := applicationcredentials.Create(ctx, owner.Identity(), user.ID, applicationcredentials.CreateOpts{
		Name: env.Name("tenant-credential"),
	}).Extract()
	require.NoError(t, err)
	delegation := login
	delegation.Auth = gophercloud.AuthOptions{
		IdentityEndpoint:            login.Auth.IdentityEndpoint,
		ApplicationCredentialID:     credential.ID,
		ApplicationCredentialSecret: credential.Secret,
	}
	app := env.session(delegation, tenantIdentity)

	var compute, image, network, volume *gophercloud.ServiceClient
	env.Quietly(func() {
		compute, image, network, volume = app.Compute(), app.Image(), app.Network(), app.Volume()
	})
	remover := admin.Image()
	picture, err := images.Create(ctx, image, images.CreateOpts{
		Name: env.Name("image"), ContainerFormat: "bare", DiskFormat: "qcow2",
	}).Extract()
	require.NoError(t, err)
	imageID := picture.ID
	env.Cleanup("image "+imageID, func(ctx context.Context) error {
		return images.Delete(ctx, remover, imageID).ExtractErr()
	})
	require.NoError(t, imagedata.Upload(ctx, image, imageID, bytes.NewReader(imagePayload(t))).ExtractErr())
	env.Alias(imageID, "image")
	net, err := networks.Create(ctx, network, networks.CreateOpts{Name: env.Name("network")}).Extract()
	require.NoError(t, err)
	networkAdmin := admin.Network()
	env.Cleanup("network "+net.ID, func(ctx context.Context) error {
		return networks.Delete(ctx, networkAdmin, net.ID).ExtractErr()
	})
	_, err = subnets.Create(ctx, network, subnets.CreateOpts{
		NetworkID: net.ID, CIDR: "192.0.2.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	var flavorID string
	env.Quietly(func() { flavorID = smallestFlavor(t, env, compute) })
	env.Alias(flavorID, "flavor")
	boot := servers.CreateOpts{
		Name: env.Name("server"), ImageRef: imageID, FlavorRef: flavorID,
		Networks: []servers.Network{{UUID: net.ID}},
	}
	server, err := servers.Create(ctx, compute, boot, nil).Extract()
	require.NoError(t, err)
	env.Cleanup("server "+server.ID, func(ctx context.Context) error {
		return servers.Delete(ctx, admin.Compute(), server.ID).ExtractErr()
	})
	expectServerStatus(t, env, compute, server.ID, "ACTIVE")
	data, err := volumes.Create(ctx, volume, volumes.CreateOpts{Name: env.Name("volume"), Size: 1}, nil).Extract()
	require.NoError(t, err)
	volumeAdmin := admin.Volume()
	env.Cleanup("volume "+data.ID, func(ctx context.Context) error {
		return volumes.Delete(ctx, volumeAdmin, data.ID, nil).ExtractErr()
	})
	env.Complete(VolumeCreate, data.ID)
	env.Poll("available volume", func(ctx context.Context) error {
		return volumes.WaitForStatus(ctx, volume, data.ID, "available")
	})

	_, err = servers.Create(ctx, compute, boot, nil).Extract()
	assertStatusCode(t, err, http.StatusForbidden)
	_, err = networks.Create(ctx, network, networks.CreateOpts{Name: env.Name("over")}).Extract()
	assertStatusCode(t, err, http.StatusConflict)
	_, err = volumes.Create(ctx, volume, volumes.CreateOpts{Size: 1}, nil).Extract()
	assertStatusCode(t, err, http.StatusRequestEntityTooLarge)

	refused := func(session *Session, identityCode int) {
		t.Helper()
		calls := []func() error{
			func() error { return servers.Get(ctx, compute, server.ID).Err },
			func() error { return networks.Get(ctx, network, net.ID).Err },
			func() error { return volumes.Get(ctx, volume, data.ID).Err },
			func() error { return images.Get(ctx, image, imageID).Err },
		}
		for _, call := range calls {
			assertStatusCode(t, call(), http.StatusUnauthorized)
		}
		assertStatusCode(t, projects.Get(ctx, session.Identity(), project.ID).Err, identityCode)
	}
	reauthenticate := func() *Session {
		t.Helper()
		session := env.session(delegation, tenantIdentity)
		env.Quietly(func() {
			compute, image, network, volume = session.Compute(), session.Image(), session.Network(), session.Volume()
		})
		return session
	}
	authenticate := func(credentials Credentials, code int) {
		t.Helper()
		options := credentials.Auth
		result := tokens.Create(ctx, keystone, &tokens.AuthOptions{
			UserID: options.UserID, Password: options.Password,
			ApplicationCredentialID:     options.ApplicationCredentialID,
			ApplicationCredentialSecret: options.ApplicationCredentialSecret,
		})
		assertStatusCode(t, result.Err, code)
	}
	enabled, disabled := true, false

	_, err = users.Update(ctx, keystone, user.ID, users.UpdateOpts{Enabled: &disabled}).Extract()
	require.NoError(t, err)
	refused(app, http.StatusUnauthorized)
	authenticate(login, http.StatusUnauthorized)
	authenticate(delegation, http.StatusUnauthorized)
	_, err = users.Update(ctx, keystone, user.ID, users.UpdateOpts{Enabled: &enabled}).Extract()
	require.NoError(t, err)
	refused(app, http.StatusUnauthorized)
	time.Sleep(time.Second)
	app = reauthenticate()
	require.NoError(t, servers.Get(ctx, compute, server.ID).Err)

	_, err = projects.Update(ctx, keystone, project.ID, projects.UpdateOpts{Enabled: &disabled}).Extract()
	require.NoError(t, err)
	refused(app, http.StatusNotFound)
	authenticate(delegation, http.StatusNotFound)
	_, err = projects.Update(ctx, keystone, project.ID, projects.UpdateOpts{Enabled: &enabled}).Extract()
	require.NoError(t, err)
	app = reauthenticate()

	require.NoError(t, users.Delete(ctx, keystone, user.ID).ExtractErr())
	refused(app, http.StatusNotFound)
	authenticate(delegation, http.StatusNotFound)
	require.NoError(t, projects.Delete(ctx, keystone, project.ID).ExtractErr())

	left, err := servers.Get(ctx, admin.Compute(), server.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, project.ID, left.TenantID)
	assert.Equal(t, user.ID, left.UserID)
	require.NoError(t, volumes.Get(ctx, admin.Volume(), data.ID).Err)
	require.NoError(t, networks.Get(ctx, admin.Network(), net.ID).Err)
	require.NoError(t, images.Get(ctx, admin.Image(), imageID).Err)

	deleteServer(t, env, admin.Compute(), server.ID)
	deleteVolume(t, env, admin.Volume(), data.ID)
	require.NoError(t, images.Delete(ctx, admin.Image(), imageID).ExtractErr())
	require.NoError(t, networks.Delete(ctx, admin.Network(), net.ID).ExtractErr())
}
