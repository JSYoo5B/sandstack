package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L521-L568
func TestGophercloudSelectsImageNamesWithQuotedMembershipOperands(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client, foreign := imageClients(t, provider)[0], imageClients(t, second)[0]
	create := func(client *gophercloud.ServiceClient, name, distro string) images.Image {
		t.Helper()
		private := images.ImageVisibilityPrivate
		created, err := images.Create(t.Context(), client, images.CreateOpts{
			Name: name, Visibility: &private, ContainerFormat: "bare", DiskFormat: "qcow2",
		}).Extract()
		require.NoError(t, err)
		_, err = images.Update(t.Context(), client, created.ID, images.UpdateOpts{
			images.UpdateImageProperty{Op: images.AddOp, Name: "os_distro", Value: distro},
		}).Extract()
		require.NoError(t, err)
		current, err := images.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		return *current
	}
	a := create(client, "alpha, release", "ubuntu")
	b := create(client, " beta ", "ubuntu")
	excluded := create(client, "alpha, release", "debian")
	foreignImage := create(foreign, " beta ", "ubuntu")
	ubuntu := "ubuntu"
	query := `in:"alpha, release"," beta "`
	list := func(client *gophercloud.ServiceClient, name, owner string) []images.Image {
		t.Helper()
		pages, err := images.List(client, imageOSListOpts{
			ListOpts: images.ListOpts{Name: name, Owner: owner, Status: images.ImageStatusQueued, Limit: 1},
			Distro:   &ubuntu,
		}).AllPages(t.Context())
		require.NoError(t, err)
		found, err := images.ExtractImages(pages)
		require.NoError(t, err)
		return found
	}
	found := list(client, query, a.Owner)
	require.Len(t, found, 2)
	assert.ElementsMatch(t, []images.Image{a, b}, found)
	assert.Equal(t, []images.Image{a}, list(client, "eq:alpha, release", a.Owner))
	assert.Equal(t, []images.Image{b}, list(client, "eq: beta ", a.Owner))
	assert.Empty(t, list(client, "eq:beta", a.Owner))
	assert.Equal(t, []images.Image{foreignImage}, list(foreign, query, ""))
	assert.Empty(t, list(foreign, query, a.Owner))
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+b.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	renamed, err := images.Update(t.Context(), client, a.ID, images.UpdateOpts{
		images.ReplaceImageName{NewName: "renamed%2F+image"},
	}).Extract()
	require.NoError(t, err)
	want := a
	want.Name, want.UpdatedAt = "renamed%2F+image", renamed.UpdatedAt
	assert.Equal(t, &want, renamed)
	assert.Equal(t, []images.Image{b}, list(client, query, a.Owner))
	assert.Equal(t, []images.Image{*renamed}, list(client, "eq:renamed%2F+image", a.Owner))
	_, err = images.Get(t.Context(), client, b.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(t.Context(), client, b.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &b, recovered)
	unchanged, err := images.Get(t.Context(), client, excluded.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &excluded, unchanged)
}
