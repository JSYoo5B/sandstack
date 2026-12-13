package conformance

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/members"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func imagePolicyRoles(t *testing.T, env *Env) {
	readerSession := env.Reader()
	reader := readerSession.Image()
	owner := env.Primary().Image()
	ctx := env.Ctx()

	assert.Empty(t, listImages(t, env, reader, images.ListOpts{Name: env.Name("image")}))

	_, err := images.Create(ctx, reader, images.CreateOpts{
		Name: env.Name("image"), ContainerFormat: "bare", DiskFormat: "qcow2",
	}).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	shared := images.ImageVisibilityShared
	image := createImage(t, env, owner, env.Name("shared"), &shared)
	member, err := members.Create(ctx, owner, image.ID, readerSession.ProjectID()).Extract()
	require.NoError(t, err)

	assert.Equal(t, "pending", member.Status)

	visible, err := images.Get(ctx, reader, image.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, image.Name, visible.Name)

	shown, err := members.Get(ctx, reader, image.ID, readerSession.ProjectID()).Extract()
	require.NoError(t, err)

	assert.Equal(t, "pending", shown.Status)

	_, err = members.Update(ctx, reader, image.ID, readerSession.ProjectID(), members.UpdateOpts{
		Status: "accepted",
	}).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	_, err = images.Update(ctx, reader, image.ID, images.UpdateOpts{
		images.ReplaceImageName{NewName: env.Name("renamed")},
	}).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	err = images.Delete(ctx, reader, image.ID).ExtractErr()

	assertStatusCode(t, err, http.StatusForbidden)

	require.NoError(t, members.Delete(ctx, owner, image.ID, readerSession.ProjectID()).ExtractErr())
	_, err = images.Get(ctx, reader, image.ID).Extract()

	assertStatusCode(t, err, http.StatusNotFound)
}

func imageAdminVisibility(t *testing.T, env *Env) {
	owner := env.Primary().Image()
	admin := env.Admin().Image()
	ctx := env.Ctx()
	private := images.ImageVisibilityPrivate
	image := createImage(t, env, owner, env.Name("private"), &private)

	read, err := images.Get(ctx, admin, image.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, image.Name, read.Name)
	assert.Equal(t, []string{image.ID}, imageIDs(listImages(t, env, admin, images.ListOpts{Name: image.Name})))

	_, err = images.Update(ctx, owner, image.ID, images.UpdateOpts{
		images.UpdateVisibility{Visibility: images.ImageVisibilityPublic},
	}).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	published := updateImage(t, env, admin, image.ID, images.UpdateVisibility{Visibility: images.ImageVisibilityPublic})

	assert.Equal(t, images.ImageVisibilityPublic, published.Visibility)

	seen, err := images.Get(ctx, owner, image.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, images.ImageVisibilityPublic, seen.Visibility)

	restored := updateImage(t, env, admin, image.ID, images.UpdateVisibility{Visibility: images.ImageVisibilityPrivate})

	assert.Equal(t, images.ImageVisibilityPrivate, restored.Visibility)

	require.NoError(t, images.Delete(ctx, owner, image.ID).ExtractErr())
	_, err = images.Get(ctx, admin, image.ID).Extract()

	assertStatusCode(t, err, http.StatusNotFound)
}
