package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/schedulerstats"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/services"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumetypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const genericGroupMicroversion = "3.14"

func volumeAdminGroups(t *testing.T, env *Env) {
	admin := env.Admin().Volume()
	member := env.Primary().Volume()
	admin.Microversion = genericGroupMicroversion
	member.Microversion = genericGroupMicroversion
	ctx := env.Ctx()
	var volumeType *volumetypes.VolumeType
	env.Quietly(func() {
		var err error
		volumeType, err = volumetypes.Get(ctx, member, "default").Extract()
		require.NoError(t, err)
	})
	typeBody := map[string]any{"group_type": map[string]any{
		"name": env.Name("group-type"), "description": "conformance group type", "is_public": true,
	}}

	_, err := member.Post(ctx, member.ServiceURL("group_types"), typeBody, nil, nil)

	assertStatusCode(t, err, http.StatusForbidden)

	groupType := createVolumeResource(t, env, admin, "group_types", "group_type", typeBody)
	env.Cleanup("group type "+groupType, func(ctx context.Context) error {
		_, err := admin.Delete(ctx, admin.ServiceURL("group_types", groupType), nil)
		return err
	})
	group := createVolumeResource(t, env, member, "groups", "group", map[string]any{"group": map[string]any{
		"name": env.Name("group"), "group_type": groupType, "volume_types": []string{volumeType.ID},
	}})
	deleteGroup := func(ctx context.Context) error {
		_, err := member.Post(ctx, member.ServiceURL("groups", group, "action"), map[string]any{
			"delete": map[string]any{"delete-volumes": true},
		}, nil, nil)
		return err
	}
	groupGone := func(ctx context.Context) error {
		_, err := member.Get(ctx, member.ServiceURL("groups", group), nil, nil)
		return err
	}
	env.Cleanup("volume group "+group, func(ctx context.Context) error {
		if err := deleteGroup(ctx); err != nil {
			return err
		}
		return waitUntilGone(ctx, groupGone)
	})
	waitForVolumeResource(t, env, member, "groups", "group", group)

	volume := createVolumeResource(t, env, member, "volumes", "volume", map[string]any{"volume": map[string]any{
		"name": env.Name("member"), "size": 1, "group_id": group, "volume_type": volumeType.ID,
	}})
	cleanupGroupedVolume(env, member, volume)
	env.Complete(VolumeCreate, volume)
	env.Poll("available grouped volume", func(ctx context.Context) error {
		return volumes.WaitForStatus(ctx, member, volume, "available")
	})

	assertStatusCode(t, volumes.Delete(ctx, member, volume, nil).ExtractErr(), http.StatusBadRequest)

	snapshot := createVolumeResource(t, env, member, "group_snapshots", "group_snapshot",
		map[string]any{"group_snapshot": map[string]any{
			"name": env.Name("group-snapshot"), "group_id": group,
		}})
	snapshotURL := member.ServiceURL("group_snapshots", snapshot)
	snapshotGone := func(ctx context.Context) error {
		_, err := member.Get(ctx, snapshotURL, nil, nil)
		return err
	}
	env.Cleanup("group snapshot "+snapshot, func(ctx context.Context) error {
		if _, err := member.Delete(ctx, snapshotURL, nil); err != nil {
			return err
		}
		return waitUntilGone(ctx, snapshotGone)
	})
	waitForVolumeResource(t, env, member, "group_snapshots", "group_snapshot", snapshot)
	pages, err := snapshots.List(member, snapshots.ListOpts{VolumeID: volume}).AllPages(ctx)
	require.NoError(t, err)
	members, err := snapshots.ExtractSnapshots(pages)
	require.NoError(t, err)

	assert.Len(t, members, 1)
	assertStatusCode(t, deleteGroup(ctx), http.StatusBadRequest)

	_, err = admin.Delete(ctx, admin.ServiceURL("group_types", groupType), nil)

	assertStatusCode(t, err, http.StatusBadRequest)

	_, err = member.Delete(ctx, snapshotURL, nil)
	require.NoError(t, err)
	env.PollUntilGone("deleted group snapshot", snapshotGone)
	require.NoError(t, deleteGroup(ctx))
	env.PollUntilGone("deleted volume group", groupGone)
	env.PollUntilGone("volume deleted with its group", func(ctx context.Context) error {
		return volumes.Get(ctx, member, volume).Err
	})
}

func volumeRetype(t *testing.T, env *Env) {
	admin := env.Admin().Volume()
	primary := env.Primary()
	member := primary.Volume()
	ctx := env.Ctx()
	private := false
	target, err := volumetypes.Create(ctx, admin, volumetypes.CreateOpts{
		Name: env.Name("type"), IsPublic: &private,
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("volume type "+target.ID, func(ctx context.Context) error {
		return volumetypes.Delete(ctx, admin, target.ID).ExtractErr()
	})
	require.NoError(t, volumetypes.AddAccess(ctx, admin, target.ID, volumetypes.AddAccessOpts{
		Project: primary.ProjectID(),
	}).ExtractErr())
	volume := createAvailableVolume(t, env, member, volumes.CreateOpts{Name: env.Name("volume"), Size: 1})
	opts := volumes.ChangeTypeOpts{NewType: target.Name, MigrationPolicy: volumes.MigrationPolicyNever}

	require.NoError(t, volumes.ChangeType(ctx, member, volume.ID, opts).ExtractErr())
	env.Poll("retyped volume", func(ctx context.Context) error {
		return gophercloud.WaitFor(ctx, func(ctx context.Context) (bool, error) {
			current, err := volumes.Get(ctx, member, volume.ID).Extract()
			if err != nil {
				return false, err
			}
			return current.Status == "available" && current.VolumeType == target.Name, nil
		})
	})

	assertStatusCode(t, volumes.ChangeType(ctx, member, volume.ID, opts).ExtractErr(), http.StatusBadRequest)
	assertStatusCode(t, volumes.ChangeType(ctx, member, volume.ID, volumes.ChangeTypeOpts{
		NewType: env.Name("absent-type"),
	}).ExtractErr(), http.StatusNotFound)
	assertStatusCode(t, volumetypes.Delete(ctx, admin, target.ID).ExtractErr(), http.StatusBadRequest)

	deleteVolume(t, env, member, volume.ID)
	require.NoError(t, volumetypes.Delete(ctx, admin, target.ID).ExtractErr())
}

// The services and pools of a cloud are its own configuration, so their reads
// are not recorded.
func volumeAdminBackends(t *testing.T, env *Env) {
	admin := env.Admin().Volume()
	member := env.Primary().Volume()
	ctx := env.Ctx()
	var records []services.Service
	var pools []schedulerstats.StoragePool
	env.Quietly(func() {
		pages, err := services.List(admin, services.ListOpts{Binary: "cinder-volume"}).AllPages(ctx)
		require.NoError(t, err)
		records, err = services.ExtractServices(pages)
		require.NoError(t, err)
		pages, err = schedulerstats.List(admin, schedulerstats.ListOpts{Detail: true}).AllPages(ctx)
		require.NoError(t, err)
		pools, err = schedulerstats.ExtractStoragePools(pages)
		require.NoError(t, err)
	})

	require.NotEmpty(t, records)
	for _, record := range records {
		assert.Equal(t, "cinder-volume", record.Binary)
		assert.NotEmpty(t, record.Host)
	}
	require.NotEmpty(t, pools)
	for _, pool := range pools {
		assert.NotEmpty(t, pool.Name)
	}

	_, err := member.Get(ctx, member.ServiceURL("os-services"), nil, nil)

	assertStatusCode(t, err, http.StatusForbidden)

	_, err = member.Get(ctx, member.ServiceURL("scheduler-stats", "get_pools"), nil, nil)

	assertStatusCode(t, err, http.StatusForbidden)
}

func createVolumeResource(
	t *testing.T, env *Env, client *gophercloud.ServiceClient, collection, member string, body map[string]any,
) string {
	t.Helper()
	var created map[string]struct {
		ID string `json:"id"`
	}
	_, err := client.Post(env.Ctx(), client.ServiceURL(collection), body, &created, &gophercloud.RequestOpts{
		OkCodes: []int{http.StatusOK, http.StatusAccepted},
	})
	require.NoError(t, err)
	require.NotEmpty(t, created[member].ID)
	return created[member].ID
}

func waitForVolumeResource(
	t *testing.T, env *Env, client *gophercloud.ServiceClient, collection, member, id string,
) {
	t.Helper()
	env.Poll("available "+member, func(ctx context.Context) error {
		return gophercloud.WaitFor(ctx, func(ctx context.Context) (bool, error) {
			var current map[string]struct {
				Status string `json:"status"`
			}
			_, err := client.Get(ctx, client.ServiceURL(collection, id), &current, nil)
			return current[member].Status == "available", err
		})
	})
}

func cleanupGroupedVolume(env *Env, client *gophercloud.ServiceClient, id string) {
	env.Cleanup("grouped volume "+id, func(ctx context.Context) error {
		err := volumes.Delete(ctx, client, id, nil).ExtractErr()
		if gophercloud.ResponseCodeIs(err, http.StatusBadRequest) {
			// The volume is still in its group, whose cleanup deletes it.
			return nil
		}
		return err
	})
}
