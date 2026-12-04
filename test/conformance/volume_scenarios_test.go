package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/attachments"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/transfers"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumetypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const absentVolumeResourceID = "8d3c9f4e-2b1a-4c5d-9e6f-7a8b9c0d1e2f"

func volumeLifecycle(t *testing.T, env *Env) {
	client := env.Primary().Volume()
	name := env.Name("volume")

	created := createAvailableVolume(t, env, client, volumes.CreateOpts{Name: name, Size: 1})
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

	created := createAvailableVolume(t, env, client, volumes.CreateOpts{Name: env.Name("volume"), Size: 1})
	fetched := volumes.Get(env.Ctx(), client, created.ID)
	require.NoError(t, fetched.Err)
	body, ok := fetched.Body.(map[string]any)
	require.True(t, ok)
	detail, ok := body["volume"].(map[string]any)
	require.True(t, ok)

	assert.Contains(t, detail, "group_id")

	deleteVolume(t, env, client, created.ID)
}

func volumeUpdateAndMetadata(t *testing.T, env *Env) {
	client := env.Primary().Volume()
	created := createAvailableVolume(t, env, client, volumes.CreateOpts{
		Name: env.Name("volume"), Size: 1, Description: "first",
		Metadata: map[string]string{"run": env.Name("tag"), "stage": "created"},
	})

	renamed := env.Name("renamed")
	description := "second"
	updated, err := volumes.Update(env.Ctx(), client, created.ID, volumes.UpdateOpts{
		Name: &renamed, Description: &description,
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, renamed, updated.Name)
	assert.Equal(t, description, updated.Description)

	metadataURL := client.ServiceURL("volumes", created.ID, "metadata")
	var metadata struct {
		Metadata map[string]string `json:"metadata"`
	}
	_, err = client.Get(env.Ctx(), metadataURL, &metadata, nil)
	require.NoError(t, err)

	assert.Equal(t, "created", metadata.Metadata["stage"])

	_, err = client.Post(env.Ctx(), metadataURL, map[string]any{
		"metadata": map[string]string{"stage": "merged", "extra": "value"},
	}, &metadata, &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)

	assert.Equal(t, "merged", metadata.Metadata["stage"])
	assert.Equal(t, "value", metadata.Metadata["extra"])

	var item struct {
		Meta map[string]string `json:"meta"`
	}
	_, err = client.Put(env.Ctx(), client.ServiceURL("volumes", created.ID, "metadata", "extra"), map[string]any{
		"meta": map[string]string{"extra": "changed"},
	}, &item, &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)
	_, err = client.Get(env.Ctx(), client.ServiceURL("volumes", created.ID, "metadata", "extra"), &item, nil)
	require.NoError(t, err)

	assert.Equal(t, "changed", item.Meta["extra"])

	_, err = client.Delete(env.Ctx(), client.ServiceURL("volumes", created.ID, "metadata", "extra"),
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)
	_, err = client.Get(env.Ctx(), client.ServiceURL("volumes", created.ID, "metadata", "extra"), &item, nil)

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	metadata.Metadata = nil
	_, err = client.Put(env.Ctx(), metadataURL, map[string]any{
		"metadata": map[string]string{"run": env.Name("tag")},
	}, &metadata, &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)

	assert.Equal(t, map[string]string{"run": env.Name("tag")}, metadata.Metadata)

	fetched, err := volumes.Get(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, map[string]string{"run": env.Name("tag")}, fetched.Metadata)

	deleteVolume(t, env, client, created.ID)
}

func volumeListFilters(t *testing.T, env *Env) {
	client := env.Primary().Volume()
	tag := map[string]string{"run": env.Name("tag")}
	first := createAvailableVolume(t, env, client, volumes.CreateOpts{Name: env.Name("first"), Size: 1, Metadata: tag})
	second := createAvailableVolume(t, env, client, volumes.CreateOpts{Name: env.Name("second"), Size: 1, Metadata: tag})

	pages, err := volumes.List(client, volumes.ListOpts{Metadata: tag, Sort: "name:asc"}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)

	require.Len(t, listed, 2)
	assert.Equal(t, first.ID, listed[0].ID)
	assert.Equal(t, second.ID, listed[1].ID)

	page, err := volumes.List(client, volumes.ListOpts{Metadata: tag, Sort: "name:desc", Limit: 1}).AllPages(env.Ctx())
	require.NoError(t, err)
	paged, err := volumes.ExtractVolumes(page)
	require.NoError(t, err)

	require.Len(t, paged, 2)
	assert.Equal(t, second.ID, paged[0].ID)
	assert.Equal(t, first.ID, paged[1].ID)

	pages, err = volumes.List(client, volumes.ListOpts{Metadata: tag, Status: "error"}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err = volumes.ExtractVolumes(pages)
	require.NoError(t, err)

	assert.Empty(t, listed)

	deleteVolume(t, env, client, first.ID)
	deleteVolume(t, env, client, second.ID)
}

func volumeActions(t *testing.T, env *Env) {
	client := env.Primary().Volume()
	created := createAvailableVolume(t, env, client, volumes.CreateOpts{Name: env.Name("volume"), Size: 1})
	actionURL := client.ServiceURL("volumes", created.ID, "action")

	_, err := client.Post(env.Ctx(), actionURL, map[string]any{
		"os-update_readonly_flag": map[string]any{"readonly": true},
	}, nil, &gophercloud.RequestOpts{OkCodes: []int{http.StatusAccepted}})
	require.NoError(t, err)
	err = volumes.SetBootable(env.Ctx(), client, created.ID, volumes.BootableOpts{Bootable: true}).ExtractErr()
	require.NoError(t, err)
	fetched, err := volumes.Get(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "true", fetched.Bootable)
	assert.Equal(t, "True", fetched.Metadata["readonly"])

	err = volumes.Reserve(env.Ctx(), client, created.ID).ExtractErr()
	require.NoError(t, err)
	reserved, err := volumes.Get(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "attaching", reserved.Status)

	err = volumes.ExtendSize(env.Ctx(), client, created.ID, volumes.ExtendSizeOpts{NewSize: 2}).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	err = volumes.Unreserve(env.Ctx(), client, created.ID).ExtractErr()
	require.NoError(t, err)
	unreserved, err := volumes.Get(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "available", unreserved.Status)

	_, err = client.Post(env.Ctx(), actionURL, map[string]any{"os-unknown": nil}, nil, nil)

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	deleteVolume(t, env, client, created.ID)
}

func volumeSnapshots(t *testing.T, env *Env) {
	client := env.Primary().Volume()
	source := createAvailableVolume(t, env, client, volumes.CreateOpts{Name: env.Name("source"), Size: 1})

	snapshot, err := snapshots.Create(env.Ctx(), client, snapshots.CreateOpts{
		VolumeID: source.ID, Name: env.Name("snapshot"), Description: "first",
		Metadata: map[string]string{"stage": "created"},
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("snapshot "+snapshot.ID, func(ctx context.Context) error {
		err := snapshots.Delete(ctx, client, snapshot.ID).ExtractErr()
		if err != nil {
			return err
		}
		return waitUntilGone(ctx, func(ctx context.Context) error {
			return snapshots.Get(ctx, client, snapshot.ID).Err
		})
	})
	env.Complete(SnapshotCreate, snapshot.ID)
	env.Poll("available snapshot", func(ctx context.Context) error {
		return snapshots.WaitForStatus(ctx, client, snapshot.ID, "available")
	})

	pages, err := snapshots.ListDetail(client, snapshots.ListOpts{VolumeID: source.ID}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := snapshots.ExtractSnapshots(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, snapshot.ID, listed[0].ID)

	pages, err = snapshots.List(client, snapshots.ListOpts{Name: env.Name("snapshot")}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err = snapshots.ExtractSnapshots(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)

	renamed := env.Name("renamed")
	_, err = snapshots.Update(env.Ctx(), client, snapshot.ID, snapshots.UpdateOpts{Name: &renamed}).Extract()
	require.NoError(t, err)
	_, err = snapshots.UpdateMetadata(env.Ctx(), client, snapshot.ID, snapshots.UpdateMetadataOpts{
		Metadata: map[string]any{"stage": "updated"},
	}).ExtractMetadata()
	require.NoError(t, err)
	fetched, err := snapshots.Get(env.Ctx(), client, snapshot.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, renamed, fetched.Name)
	assert.Equal(t, "updated", fetched.Metadata["stage"])

	err = volumes.Delete(env.Ctx(), client, source.ID, nil).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	clone := createAvailableVolume(t, env, client, volumes.CreateOpts{
		Name: env.Name("clone"), SnapshotID: snapshot.ID,
	})

	assert.Equal(t, 1, clone.Size)

	deleteVolume(t, env, client, clone.ID)
	err = snapshots.Delete(env.Ctx(), client, snapshot.ID).ExtractErr()
	require.NoError(t, err)
	env.PollUntilGone("deleted snapshot", func(ctx context.Context) error {
		return snapshots.Get(ctx, client, snapshot.ID).Err
	})
	deleteVolume(t, env, client, source.ID)
}

func volumeTransfers(t *testing.T, env *Env) {
	client := env.Primary().Volume()
	altClient := env.Alt().Volume()
	moved := createAvailableVolume(t, env, client, volumes.CreateOpts{Name: env.Name("moved"), Size: 1})
	kept := createAvailableVolume(t, env, client, volumes.CreateOpts{Name: env.Name("kept"), Size: 1})

	cancelled, err := transfers.Create(env.Ctx(), client, transfers.CreateOpts{
		VolumeID: kept.ID, Name: env.Name("cancelled"),
	}).Extract()
	require.NoError(t, err)
	env.Alias(cancelled.AuthKey, "auth-key")
	awaiting, err := volumes.Get(env.Ctx(), client, kept.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "awaiting-transfer", awaiting.Status)

	err = transfers.Delete(env.Ctx(), client, cancelled.ID).ExtractErr()
	require.NoError(t, err)
	restored, err := volumes.Get(env.Ctx(), client, kept.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "available", restored.Status)

	transfer, err := transfers.Create(env.Ctx(), client, transfers.CreateOpts{
		VolumeID: moved.ID, Name: env.Name("transfer"),
	}).Extract()
	require.NoError(t, err)
	env.Alias(transfer.AuthKey, "auth-key")
	env.Cleanup("transfer "+transfer.ID, func(ctx context.Context) error {
		return transfers.Delete(ctx, client, transfer.ID).ExtractErr()
	})
	fetched, err := transfers.Get(env.Ctx(), client, transfer.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, moved.ID, fetched.VolumeID)

	_, err = transfers.Accept(env.Ctx(), altClient, transfer.ID, transfers.AcceptOpts{AuthKey: "wrong"}).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	_, err = transfers.Accept(env.Ctx(), altClient, transfer.ID, transfers.AcceptOpts{AuthKey: transfer.AuthKey}).Extract()
	require.NoError(t, err)
	env.Cleanup("transferred volume "+moved.ID, func(ctx context.Context) error {
		err := volumes.Delete(ctx, altClient, moved.ID, nil).ExtractErr()
		if err != nil {
			return err
		}
		return waitUntilGone(ctx, func(ctx context.Context) error {
			return volumes.Get(ctx, altClient, moved.ID).Err
		})
	})
	owned, err := volumes.Get(env.Ctx(), altClient, moved.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "available", owned.Status)

	err = volumes.Get(env.Ctx(), client, moved.ID).Err

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	deleteVolume(t, env, altClient, moved.ID)
	deleteVolume(t, env, client, kept.ID)
}

func volumeProjectIsolation(t *testing.T, env *Env) {
	client := env.Primary().Volume()
	altClient := env.Alt().Volume()
	created := createAvailableVolume(t, env, client, volumes.CreateOpts{Name: env.Name("volume"), Size: 1})

	err := volumes.Get(env.Ctx(), altClient, created.ID).Err

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	pages, err := volumes.List(altClient, volumes.ListOpts{Name: env.Name("volume")}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)

	assert.Empty(t, listed)

	renamed := env.Name("stolen")
	err = volumes.Update(env.Ctx(), altClient, created.ID, volumes.UpdateOpts{Name: &renamed}).Err

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	err = volumes.ExtendSize(env.Ctx(), altClient, created.ID, volumes.ExtendSizeOpts{NewSize: 2}).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	_, err = snapshots.Create(env.Ctx(), altClient, snapshots.CreateOpts{
		VolumeID: created.ID, Name: env.Name("stolen"),
	}).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	err = volumes.Delete(env.Ctx(), altClient, created.ID, nil).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	deleteVolume(t, env, client, created.ID)
}

func volumeErrors(t *testing.T, env *Env) {
	client := env.Primary().Volume()

	err := volumes.Get(env.Ctx(), client, absentVolumeResourceID).Err

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	err = volumes.Delete(env.Ctx(), client, absentVolumeResourceID, nil).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	err = volumes.ExtendSize(env.Ctx(), client, absentVolumeResourceID, volumes.ExtendSizeOpts{NewSize: 2}).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	err = snapshots.Get(env.Ctx(), client, absentVolumeResourceID).Err

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	err = transfers.Get(env.Ctx(), client, absentVolumeResourceID).Err

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	_, err = volumes.Create(env.Ctx(), client, volumes.CreateOpts{
		Name: env.Name("typed"), Size: 1, VolumeType: env.Name("missing-type"),
	}, nil).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	_, err = volumes.Create(env.Ctx(), client, volumes.CreateOpts{
		Name: env.Name("sourced"), Size: 1, SnapshotID: absentVolumeResourceID,
	}, nil).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	_, err = client.Post(env.Ctx(), client.ServiceURL("volumes"), map[string]any{
		"volume": map[string]any{"name": env.Name("empty"), "size": 0},
	}, nil, &gophercloud.RequestOpts{OkCodes: []int{http.StatusAccepted}})

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	created := createAvailableVolume(t, env, client, volumes.CreateOpts{Name: env.Name("volume"), Size: 1})
	_, err = client.Get(env.Ctx(), client.ServiceURL("volumes", created.ID, "metadata", "absent"), nil, nil)

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	_, err = client.Post(env.Ctx(), client.ServiceURL("volumes", created.ID, "action"), map[string]any{
		"os-extend": map[string]any{"new_size": "large"},
	}, nil, &gophercloud.RequestOpts{OkCodes: []int{http.StatusAccepted}})

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	deleteVolume(t, env, client, created.ID)
}

func volumeTypesAndAttachments(t *testing.T, env *Env) {
	client := env.Primary().Volume()

	defaultType, err := volumetypes.Get(env.Ctx(), client, "default").Extract()
	require.NoError(t, err)
	env.Alias(defaultType.Name, "default-volume-type")

	assert.True(t, defaultType.IsPublic)

	pages, err := volumetypes.List(client, volumetypes.ListOpts{}).AllPages(env.Ctx())
	require.NoError(t, err)
	types, err := volumetypes.ExtractVolumeTypes(pages)
	require.NoError(t, err)

	assert.NotEmpty(t, types)

	client.Microversion = "3.27"
	created := createAvailableVolume(t, env, client, volumes.CreateOpts{Name: env.Name("volume"), Size: 1})
	attachment, err := attachments.Create(env.Ctx(), client, attachments.CreateOpts{
		VolumeUUID: created.ID, InstanceUUID: absentVolumeResourceID,
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("attachment "+attachment.ID, func(ctx context.Context) error {
		return attachments.Delete(ctx, client, attachment.ID).ExtractErr()
	})

	assert.Equal(t, "reserved", attachment.Status)

	fetched, err := attachments.Get(env.Ctx(), client, attachment.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, created.ID, fetched.VolumeID)

	pages, err = attachments.List(client, attachments.ListOpts{VolumeID: created.ID}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := attachments.ExtractAttachments(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)

	reserved, err := volumes.Get(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "reserved", reserved.Status)

	client.Microversion = "3.44"
	err = attachments.Complete(env.Ctx(), client, attachment.ID).ExtractErr()
	require.NoError(t, err)
	attached, err := volumes.Get(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "in-use", attached.Status)

	err = attachments.Delete(env.Ctx(), client, attachment.ID).ExtractErr()
	require.NoError(t, err)
	env.Poll("detached volume", func(ctx context.Context) error {
		return volumes.WaitForStatus(ctx, client, created.ID, "available")
	})

	client.Microversion = "3.13"
	var groups struct {
		Groups []map[string]any `json:"groups"`
	}
	_, err = client.Get(env.Ctx(), client.ServiceURL("groups"), &groups, nil)
	require.NoError(t, err)

	assert.Empty(t, groups.Groups)

	_, err = client.Get(env.Ctx(), client.ServiceURL("groups", absentVolumeResourceID), nil, nil)

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	deleteVolume(t, env, client, created.ID)
}

func createAvailableVolume(
	t *testing.T, env *Env, client *gophercloud.ServiceClient, opts volumes.CreateOpts,
) *volumes.Volume {
	t.Helper()
	created, err := volumes.Create(env.Ctx(), client, opts, nil).Extract()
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
