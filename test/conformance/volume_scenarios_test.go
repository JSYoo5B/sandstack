package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func volumeLifecycle(t *testing.T, env *Env) {
	client := env.Primary().Volume()
	name := env.Name("volume")

	created := createAvailableVolume(t, env, client, name)
	fetched, err := volumes.Get(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, name, fetched.Name)
	assert.Equal(t, 1, fetched.Size)
	assert.Equal(t, "available", fetched.Status)

	pages, err := volumes.List(client, volumes.ListOpts{Name: name}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, created.ID, listed[0].ID)

	err = volumes.ExtendSize(env.Ctx(), client, created.ID, volumes.ExtendSizeOpts{NewSize: 2}).ExtractErr()
	require.NoError(t, err)
	env.Complete(VolumeExtend, created.ID)
	env.Poll("extended volume", func(ctx context.Context) error {
		return volumes.WaitForStatus(ctx, client, created.ID, "available")
	})
	extended, err := volumes.Get(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, 2, extended.Size)

	err = volumes.ExtendSize(env.Ctx(), client, created.ID, volumes.ExtendSizeOpts{NewSize: 1}).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	deleteVolume(t, env, client, created.ID)
}

func volumeMicroversionGroupField(t *testing.T, env *Env) {
	client := env.Primary().Volume()
	client.Microversion = "3.13"

	created := createAvailableVolume(t, env, client, env.Name("volume"))
	fetched := volumes.Get(env.Ctx(), client, created.ID)
	require.NoError(t, fetched.Err)
	body, ok := fetched.Body.(map[string]any)
	require.True(t, ok)
	detail, ok := body["volume"].(map[string]any)
	require.True(t, ok)

	assert.Contains(t, detail, "group_id")

	deleteVolume(t, env, client, created.ID)
}

func createAvailableVolume(t *testing.T, env *Env, client *gophercloud.ServiceClient, name string) *volumes.Volume {
	t.Helper()
	created, err := volumes.Create(env.Ctx(), client, volumes.CreateOpts{Name: name, Size: 1}, nil).Extract()
	require.NoError(t, err)
	env.Cleanup("volume "+created.ID, func(ctx context.Context) error {
		err := volumes.Delete(ctx, client, created.ID, nil).ExtractErr()
		if err != nil {
			return err
		}
		return waitUntilGone(ctx, func(ctx context.Context) error {
			return volumes.Get(ctx, client, created.ID).Err
		})
	})

	env.Complete(VolumeCreate, created.ID)
	env.Poll("available volume", func(ctx context.Context) error {
		return volumes.WaitForStatus(ctx, client, created.ID, "available")
	})
	return created
}

func deleteVolume(t *testing.T, env *Env, client *gophercloud.ServiceClient, id string) {
	t.Helper()
	err := volumes.Delete(env.Ctx(), client, id, nil).ExtractErr()
	require.NoError(t, err)
	env.PollUntilGone("deleted volume", func(ctx context.Context) error {
		return volumes.Get(ctx, client, id).Err
	})
}
