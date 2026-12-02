package server_test

import (
	"maps"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudSelectsImagesByDistroAndLiveVersion(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	client, foreign := imageClients(t, provider)[0], imageClients(t, secondary)[0]
	ubuntu, debian, v22, v24, empty := "ubuntu", "debian", "22", "24", ""
	create := func(client *gophercloud.ServiceClient, distro, version *string) images.Image {
		t.Helper()
		private := images.ImageVisibilityPrivate
		created, err := images.Create(t.Context(), client, images.CreateOpts{
			Name: "OS version choice", Visibility: &private, ContainerFormat: "bare", DiskFormat: "qcow2",
		}).Extract()
		require.NoError(t, err)
		for _, property := range []struct {
			name  string
			value *string
		}{{"os_distro", distro}, {"os_version", version}} {
			if property.value == nil {
				continue
			}
			_, err = images.Update(t.Context(), client, created.ID, images.UpdateOpts{
				images.UpdateImageProperty{Op: images.AddOp, Name: property.name, Value: *property.value},
			}).Extract()
			require.NoError(t, err)
		}
		current, err := images.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		return *current
	}
	a, b := create(client, &ubuntu, &v22), create(client, &ubuntu, &v22)
	newer, otherOS := create(client, &ubuntu, &v24), create(client, &debian, &v22)
	blank, missingVersion := create(client, &ubuntu, &empty), create(client, &ubuntu, nil)
	missingDistro := create(client, nil, &v22)
	foreignImage := create(foreign, &ubuntu, &v22)
	list := func(client *gophercloud.ServiceClient, distro, version *string, owner string) []images.Image {
		t.Helper()
		pages, err := images.List(client, imageOSListOpts{
			ListOpts: images.ListOpts{
				Name: "OS version choice", Status: images.ImageStatusQueued, Owner: owner, Limit: 1,
			},
			Distro: distro, Version: version,
		}).AllPages(t.Context())
		require.NoError(t, err)
		found, err := images.ExtractImages(pages)
		require.NoError(t, err)
		return found
	}
	assert.ElementsMatch(t, []images.Image{a, b}, list(client, &ubuntu, &v22, a.Owner))
	assert.ElementsMatch(t, []images.Image{a, b, otherOS, missingDistro}, list(client, nil, &v22, a.Owner))
	assert.ElementsMatch(t, []images.Image{a, b, newer, blank, missingVersion}, list(client, &ubuntu, nil, a.Owner))
	assert.Equal(t, []images.Image{blank}, list(client, &ubuntu, &empty, a.Owner))
	assert.Equal(t, []images.Image{otherOS}, list(client, &debian, &v22, a.Owner))
	assert.Empty(t, list(client, &debian, &v24, a.Owner))
	assert.Equal(t, []images.Image{foreignImage}, list(foreign, &ubuntu, &v22, ""))
	assert.Empty(t, list(foreign, &ubuntu, &v22, a.Owner))

	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+a.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	changed, err := images.Update(t.Context(), client, b.ID, images.UpdateOpts{
		images.UpdateImageProperty{Op: images.ReplaceOp, Name: "os_version", Value: v24},
	}).Extract()
	require.NoError(t, err)
	wantB := b
	wantB.Properties = maps.Clone(b.Properties)
	wantB.Properties["os_version"], wantB.UpdatedAt = v24, changed.UpdatedAt
	assert.Equal(t, &wantB, changed)
	assert.Equal(t, []images.Image{a}, list(client, &ubuntu, &v22, a.Owner))
	assert.ElementsMatch(t, []images.Image{newer, *changed}, list(client, &ubuntu, &v24, a.Owner))
	removed, err := images.Update(t.Context(), client, a.ID, images.UpdateOpts{
		images.UpdateImageProperty{Op: images.RemoveOp, Name: "os_version"},
	}).Extract()
	require.NoError(t, err)
	wantA := a
	wantA.Properties = maps.Clone(a.Properties)
	delete(wantA.Properties, "os_version")
	wantA.UpdatedAt = removed.UpdatedAt
	assert.Equal(t, &wantA, removed)
	assert.Empty(t, list(client, &ubuntu, &v22, a.Owner))
	assert.Equal(t, []images.Image{blank}, list(client, &ubuntu, &empty, a.Owner))
	assert.ElementsMatch(t, []images.Image{*removed, *changed, newer, blank, missingVersion},
		list(client, &ubuntu, nil, a.Owner))
	_, err = images.Get(t.Context(), client, a.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(t.Context(), client, a.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, removed, recovered)
}
