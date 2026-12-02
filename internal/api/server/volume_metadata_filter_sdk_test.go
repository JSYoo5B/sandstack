package server_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudFiltersLiveVolumeUserAndAdminMetadata(t *testing.T) {
	f := createBootableFilterFixtures(t)
	write := func(client *gophercloud.ServiceClient, id, method string, metadata map[string]string) volumes.Volume {
		t.Helper()
		endpoint := client.ServiceURL("volumes", id, "metadata")
		body := map[string]any{"metadata": metadata}
		options := &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}}
		var err error
		if method == http.MethodPut {
			_, err = client.Put(t.Context(), endpoint, body, nil, options)
		} else {
			_, err = client.Post(t.Context(), endpoint, body, nil, options)
		}
		require.NoError(t, err)
		current, err := volumes.Get(t.Context(), client, id).Extract()
		require.NoError(t, err)
		return *current
	}
	a := write(f.client, f.a.ID, http.MethodPut, map[string]string{
		"role": "boot", "env": "test", "readonly": "user",
	})
	b := write(f.client, f.b.ID, http.MethodPut, map[string]string{
		"role": "boot", "env": "test", "owner": "team's",
	})
	off := write(f.client, f.off.ID, http.MethodPut, map[string]string{"role": "data", "env": "test"})
	foreign := write(f.secondary, f.foreign.ID, http.MethodPut, map[string]string{"role": "boot", "env": "test"})
	list := func(client *gophercloud.ServiceClient, metadata map[string]string) []volumes.Volume {
		t.Helper()
		pages, err := volumes.List(client, volumes.ListOpts{
			Metadata: metadata, Name: "boot choice", Status: "available", Limit: 1, Sort: "id:asc",
		}).AllPages(t.Context())
		require.NoError(t, err)
		listed, err := volumes.ExtractVolumes(pages)
		require.NoError(t, err)
		return listed
	}
	filter := map[string]string{"role": "boot", "env": "test"}
	assert.ElementsMatch(t, []volumes.Volume{a, b}, list(f.client, filter))
	assert.Equal(t, []volumes.Volume{foreign}, list(f.secondary, filter))
	assert.Empty(t, list(f.client, map[string]string{"role": "boot", "env": "production"}))

	query, err := (volumes.ListOpts{Metadata: map[string]string{"role": "boot"}}).ToVolumeListQuery()
	require.NoError(t, err)
	values, err := url.ParseQuery(query[1:])
	require.NoError(t, err)
	assert.Equal(t, "{'role':'boot'}", values.Get("metadata"))
	// Gophercloud emits unescaped apostrophes inside its Python literal, so this
	// real stored value cannot be selected with the SDK's map serializer.
	assert.Empty(t, list(f.client, map[string]string{"owner": "team's"}))

	require.NoError(t, updateReadOnly(t, f.client, a.ID, true))
	adminView, err := volumes.Get(t.Context(), f.client, a.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "True", adminView.Metadata["readonly"])
	// Cinder e0d047d05006cf2b9e14dc6ce782a58f3bd553f1 DB metadata matching
	// accepts either user or admin metadata for each requested key.
	assert.Equal(t, []volumes.Volume{*adminView}, list(f.client, map[string]string{"readonly": "True"}))
	assert.Equal(t, []volumes.Volume{*adminView}, list(f.client, map[string]string{
		"readonly": "user", "role": "boot",
	}))

	b = write(f.client, b.ID, http.MethodPost, map[string]string{"env": "production"})
	assert.Equal(t, []volumes.Volume{*adminView}, list(f.client, filter))
	assert.Equal(t, []volumes.Volume{b}, list(f.client, map[string]string{"role": "boot", "env": "production"}))
	b = write(f.client, b.ID, http.MethodPut, map[string]string{})
	assert.Empty(t, b.Metadata)
	assert.Equal(t, []volumes.Volume{*adminView}, list(f.client, map[string]string{"role": "boot"}))

	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+a.ID+"/unavailable-detail", "", f.admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, []volumes.Volume{*adminView}, list(f.client, filter))
	status, _, body = request(t, f.instance, http.MethodPut,
		"/_sandstack/volume/projects/"+f.primaryID+"/unavailable-list", "", f.admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	_, err = volumes.List(f.client, volumes.ListOpts{Metadata: filter}).AllPages(t.Context())
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	assert.Equal(t, []volumes.Volume{*adminView}, list(f.client, filter))
	_, err = volumes.Get(t.Context(), f.client, a.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	for _, expected := range []volumes.Volume{*adminView, b, off, f.other, f.pending} {
		current, err := volumes.Get(t.Context(), f.client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
