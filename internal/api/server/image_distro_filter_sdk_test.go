package server_test

import (
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type imageOSListOpts struct {
	images.ListOpts
	Distro  *string
	Version *string
}

func (opts imageOSListOpts) ToImageListQuery() (string, error) {
	query, err := opts.ListOpts.ToImageListQuery()
	if err != nil {
		return "", err
	}
	values, err := url.ParseQuery(strings.TrimPrefix(query, "?"))
	if err != nil {
		return "", err
	}
	if opts.Distro != nil {
		values.Set("os_distro", *opts.Distro)
	}
	if opts.Version != nil {
		values.Set("os_version", *opts.Version)
	}
	return "?" + values.Encode(), nil
}

func TestGophercloudSelectsImagesByLiveDistroAnnotations(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	client, foreign := imageClients(t, provider)[0], imageClients(t, secondary)[0]
	ubuntu, alpine, empty := "ubuntu", "alpine", ""
	create := func(client *gophercloud.ServiceClient, distro *string) images.Image {
		t.Helper()
		private := images.ImageVisibilityPrivate
		created, err := images.Create(t.Context(), client, images.CreateOpts{
			Name: "distro choice", Visibility: &private, ContainerFormat: "bare", DiskFormat: "qcow2",
		}).Extract()
		require.NoError(t, err)
		if distro != nil {
			created, err = images.Update(t.Context(), client, created.ID, images.UpdateOpts{
				images.UpdateImageProperty{Op: images.AddOp, Name: "os_distro", Value: *distro},
			}).Extract()
			require.NoError(t, err)
		}
		current, err := images.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		return *current
	}
	a, b := create(client, &ubuntu), create(client, &ubuntu)
	c, blank, missing := create(client, &alpine), create(client, &empty), create(client, nil)
	foreignUbuntu := create(foreign, &ubuntu)
	list := func(client *gophercloud.ServiceClient, distro *string, owner string) []images.Image {
		t.Helper()
		pages, err := images.List(client, imageOSListOpts{
			ListOpts: images.ListOpts{
				Name: "distro choice", Status: images.ImageStatusQueued, Owner: owner, Limit: 1,
			},
			Distro: distro,
		}).AllPages(t.Context())
		require.NoError(t, err)
		found, err := images.ExtractImages(pages)
		require.NoError(t, err)
		return found
	}
	assert.ElementsMatch(t, []images.Image{a, b}, list(client, &ubuntu, a.Owner))
	assert.Equal(t, []images.Image{c}, list(client, &alpine, a.Owner))
	assert.Equal(t, []images.Image{blank}, list(client, &empty, a.Owner))
	assert.ElementsMatch(t, []images.Image{a, b, c, blank, missing}, list(client, nil, a.Owner))
	assert.Equal(t, []images.Image{foreignUbuntu}, list(foreign, &ubuntu, ""))
	assert.Empty(t, list(foreign, &ubuntu, a.Owner))

	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+a.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	changed, err := images.Update(t.Context(), client, b.ID, images.UpdateOpts{
		images.UpdateImageProperty{Op: images.ReplaceOp, Name: "os_distro", Value: alpine},
	}).Extract()
	require.NoError(t, err)
	wantB := b
	wantB.Properties = maps.Clone(b.Properties)
	wantB.Properties["os_distro"], wantB.UpdatedAt = alpine, changed.UpdatedAt
	assert.Equal(t, &wantB, changed)
	assert.Equal(t, []images.Image{a}, list(client, &ubuntu, a.Owner))
	assert.ElementsMatch(t, []images.Image{c, *changed}, list(client, &alpine, a.Owner))
	removed, err := images.Update(t.Context(), client, a.ID, images.UpdateOpts{
		images.UpdateImageProperty{Op: images.RemoveOp, Name: "os_distro"},
	}).Extract()
	require.NoError(t, err)
	wantA := a
	wantA.Properties = maps.Clone(a.Properties)
	delete(wantA.Properties, "os_distro")
	wantA.UpdatedAt = removed.UpdatedAt
	assert.Equal(t, &wantA, removed)
	assert.Empty(t, list(client, &ubuntu, a.Owner))
	assert.Equal(t, []images.Image{blank}, list(client, &empty, a.Owner))
	assert.ElementsMatch(t, []images.Image{*removed, *changed, c, blank, missing}, list(client, nil, a.Owner))
	_, err = images.Get(t.Context(), client, a.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(t.Context(), client, a.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, removed, recovered)
}
