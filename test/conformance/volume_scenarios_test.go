package conformance

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/attachments"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/availabilityzones"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/limits"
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

	metadataURL := client.ServiceURL("snapshots", snapshot.ID, "metadata")
	var metadata struct {
		Metadata map[string]string `json:"metadata"`
	}
	_, err = client.Post(env.Ctx(), metadataURL, map[string]any{
		"metadata": map[string]string{"extra": "value"}, "ignored": true,
	}, &metadata, &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)

	assert.Equal(t, map[string]string{"stage": "updated", "extra": "value"}, metadata.Metadata)

	var item struct {
		Meta map[string]string `json:"meta"`
	}
	itemURL := client.ServiceURL("snapshots", snapshot.ID, "metadata", "extra")
	_, err = client.Put(env.Ctx(), itemURL, map[string]any{"meta": map[string]string{"extra": "changed"}},
		&item, &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)
	_, err = client.Get(env.Ctx(), itemURL, &item, nil)
	require.NoError(t, err)

	assert.Equal(t, "changed", item.Meta["extra"])

	_, err = client.Put(env.Ctx(), client.ServiceURL("snapshots", snapshot.ID, "metadata", "other"),
		map[string]any{"meta": map[string]string{"extra": "mismatch"}}, nil,
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	_, err = client.Delete(env.Ctx(), itemURL, &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)
	_, err = client.Get(env.Ctx(), itemURL, nil, nil)

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	_, err = client.Put(env.Ctx(), metadataURL, map[string]any{"metadata": map[string]string{"stage": "replaced"}},
		&metadata, &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)
	metadata.Metadata = nil
	_, err = client.Get(env.Ctx(), metadataURL, &metadata, nil)
	require.NoError(t, err)

	assert.Equal(t, map[string]string{"stage": "replaced"}, metadata.Metadata)

	err = snapshots.Get(env.Ctx(), env.Alt().Volume(), snapshot.ID).Err

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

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

	transferPages, err := transfers.List(client, transfers.ListOpts{}).AllPages(env.Ctx())
	require.NoError(t, err)
	listedTransfers, err := transfers.ExtractTransfers(transferPages)
	require.NoError(t, err)

	assert.True(t, slices.ContainsFunc(listedTransfers, func(listed transfers.Transfer) bool {
		return listed.ID == transfer.ID
	}))

	err = transfers.Get(env.Ctx(), altClient, transfer.ID).Err

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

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

func volumeCatalog(t *testing.T, env *Env) {
	client := env.Primary().Volume()
	altClient := env.Alt().Volume()

	absolute, err := limits.Get(env.Ctx(), client).Extract()
	require.NoError(t, err)

	assert.Empty(t, absolute.Rate)

	zonePages, err := availabilityzones.List(client).AllPages(env.Ctx())
	require.NoError(t, err)
	zones, err := availabilityzones.ExtractAvailabilityZones(zonePages)
	require.NoError(t, err)

	assert.NotEmpty(t, zones)

	defaultType, err := volumetypes.Get(env.Ctx(), client, "default").Extract()
	require.NoError(t, err)
	altDefault, err := volumetypes.Get(env.Ctx(), altClient, "default").Extract()
	require.NoError(t, err)

	assert.Equal(t, defaultType.ID, altDefault.ID)

	pages, err := volumetypes.List(client, volumetypes.ListOpts{}).AllPages(env.Ctx())
	require.NoError(t, err)
	types, err := volumetypes.ExtractVolumeTypes(pages)
	require.NoError(t, err)
	var cinderDefault *volumetypes.VolumeType
	for i := range types {
		if types[i].Name == "__DEFAULT__" {
			cinderDefault = &types[i]
		}
	}
	require.NotNil(t, cinderDefault)

	assert.Equal(t, "Default Volume Type", cinderDefault.Description)

	var unknownMarker struct {
		VolumeTypes []map[string]any `json:"volume_types"`
	}
	_, err = client.Get(env.Ctx(), client.ServiceURL("types?marker="+absentVolumeResourceID), &unknownMarker, nil)
	require.NoError(t, err)

	assert.Len(t, unknownMarker.VolumeTypes, len(types))

	for _, typeID := range []string{defaultType.ID, cinderDefault.ID} {
		specs, err := volumetypes.ListExtraSpecs(env.Ctx(), client, typeID).Extract()
		require.NoError(t, err)

		assert.Empty(t, specs)

		_, err = volumetypes.GetExtraSpec(env.Ctx(), client, typeID, "volume_backend_name").Extract()

		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}

	_, err = volumetypes.ListExtraSpecs(env.Ctx(), client, "default").Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	_, err = volumetypes.CreateExtraSpecs(env.Ctx(), client, defaultType.ID, volumetypes.ExtraSpecsOpts{
		"run": env.Name("spec"),
	}).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	for _, query := range []string{"limit=abc", "offset=x"} {
		_, err = client.Get(env.Ctx(), client.ServiceURL("types?"+query), nil, nil)

		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%s: %v", query, err)
	}

	client.Microversion = "3.33"
	var filters struct {
		ResourceFilters []map[string]any `json:"resource_filters"`
	}
	_, err = client.Get(env.Ctx(), client.ServiceURL("resource_filters"), &filters, nil)
	require.NoError(t, err)

	assert.NotEmpty(t, filters.ResourceFilters)

	_, err = client.Get(env.Ctx(), client.ServiceURL("resource_filters?resource=volume"), &filters, nil)
	require.NoError(t, err)

	assert.Len(t, filters.ResourceFilters, 1)

	_, err = client.Get(env.Ctx(), client.ServiceURL("messages", absentVolumeResourceID), nil, nil)

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	_, err = client.Get(env.Ctx(), client.ServiceURL("messages?marker="+absentVolumeResourceID), nil, nil)

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	var groupTypes struct {
		GroupTypes []map[string]any `json:"group_types"`
	}
	_, err = client.Get(env.Ctx(), client.ServiceURL("group_types"), &groupTypes, nil)
	require.NoError(t, err)

	assert.NotEmpty(t, groupTypes.GroupTypes)

	var summary map[string]map[string]any
	_, err = client.Get(env.Ctx(), client.ServiceURL("volumes", "summary"), &summary, nil)
	require.NoError(t, err)

	assert.Contains(t, summary["volume-summary"], "total_count")

	client.Microversion = "3.27"
	var attachmentList struct {
		Attachments []map[string]any `json:"attachments"`
	}
	_, err = client.Get(env.Ctx(), client.ServiceURL("attachments?volume_id="+absentVolumeResourceID),
		&attachmentList, nil)
	require.NoError(t, err)

	assert.Empty(t, attachmentList.Attachments)

	_, err = client.Get(env.Ctx(), client.ServiceURL("attachments?marker="+absentVolumeResourceID), nil, nil)

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

type volumeBadRequest struct {
	method string
	url    string
	body   map[string]any
}

func volumeValidation(t *testing.T, env *Env) {
	client := env.Primary().Volume()
	created := createAvailableVolume(t, env, client, volumes.CreateOpts{Name: env.Name("volume"), Size: 1})
	volumesURL := client.ServiceURL("volumes")
	volumeURL := client.ServiceURL("volumes", created.ID)
	actionURL := client.ServiceURL("volumes", created.ID, "action")
	newVolume := func(fields map[string]any) map[string]any {
		return map[string]any{"volume": fields}
	}
	badRequests := []volumeBadRequest{
		{http.MethodPost, volumesURL, map[string]any{}},
		{http.MethodPost, volumesURL, map[string]any{"volume": "text"}},
		{http.MethodPost, volumesURL, map[string]any{"volume": map[string]any{"size": 1}, "extra": 1}},
		{http.MethodPost, volumesURL, newVolume(map[string]any{})},
		{http.MethodPost, volumesURL, newVolume(map[string]any{"size": "large"})},
		{http.MethodPost, volumesURL, newVolume(map[string]any{"size": 1, "name": 5})},
		{http.MethodPost, volumesURL, newVolume(map[string]any{"size": 1, "name": strings.Repeat("n", 256)})},
		{http.MethodPost, volumesURL, newVolume(map[string]any{"size": 1, "metadata": map[string]any{"run": 1}})},
		{http.MethodPost, volumesURL, newVolume(map[string]any{
			"size": 1, "metadata": map[string]any{"bad key!": "value"},
		})},
		{http.MethodPost, volumesURL, newVolume(map[string]any{"size": 1, "snapshot_id": "not-a-uuid"})},
		{http.MethodPost, volumesURL, newVolume(map[string]any{"size": 1, "imageRef": "not-an-image"})},
		{http.MethodPost, volumesURL, newVolume(map[string]any{"size": 1, "availability_zone": env.Name("zone")})},
		{http.MethodPost, volumesURL, newVolume(map[string]any{"size": 1, "multiattach": true})},
		{http.MethodPut, volumeURL, newVolume(map[string]any{"unknown": 1})},
		{http.MethodPut, volumeURL, newVolume(map[string]any{"description": strings.Repeat("d", 256)})},
		{http.MethodPost, volumeURL + "/metadata", map[string]any{"metadata": map[string]any{"run": "v"}, "extra": 1}},
		{http.MethodPut, volumeURL + "/metadata/run", map[string]any{"meta": map[string]any{"run": "v", "stage": "v"}}},
		{http.MethodPost, actionURL, map[string]any{"os-set_bootable": map[string]any{"bootable": "maybe"}}},
		{http.MethodPost, actionURL, map[string]any{"os-retype": map[string]any{}}},
		{http.MethodPost, actionURL, map[string]any{"os-volume_upload_image": map[string]any{}}},
		{http.MethodPost, client.ServiceURL("snapshots"), map[string]any{
			"snapshot": map[string]any{"name": env.Name("snapshot")},
		}},
		{http.MethodPost, client.ServiceURL("snapshots"), map[string]any{
			"snapshot": map[string]any{"volume_id": created.ID, "force": "maybe"},
		}},
		{http.MethodPost, client.ServiceURL("snapshots"), map[string]any{
			"snapshot": map[string]any{"volume_id": created.ID, "unknown": 1},
		}},
		{http.MethodPut, client.ServiceURL("snapshots", absentVolumeResourceID), map[string]any{
			"snapshot": map[string]any{},
		}},
		{http.MethodPost, client.ServiceURL("os-volume-transfer"), map[string]any{
			"transfer": map[string]any{"volume_id": "not-a-uuid"},
		}},
		{http.MethodPost, client.ServiceURL("os-volume-transfer"), map[string]any{
			"transfer": map[string]any{"volume_id": created.ID, "name": " "},
		}},
		{http.MethodPost, client.ServiceURL("os-volume-transfer", absentVolumeResourceID, "accept"), map[string]any{
			"accept": map[string]any{},
		}},
	}
	for _, bad := range badRequests {
		_, err := client.Request(env.Ctx(), bad.method, bad.url, &gophercloud.RequestOpts{
			JSONBody: bad.body, OkCodes: []int{http.StatusOK, http.StatusAccepted},
		})

		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%s %s: %v", bad.method, bad.url, err)
	}

	_, err := snapshots.Create(env.Ctx(), client, snapshots.CreateOpts{VolumeID: absentVolumeResourceID}).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	for _, collection := range []string{"volumes/detail", "snapshots", "snapshots/detail"} {
		_, err = client.Get(env.Ctx(), client.ServiceURL(collection+"?marker="+absentVolumeResourceID), nil, nil)

		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%s: %v", collection, err)
	}

	for _, query := range []string{"limit=abc", "limit=-1", "sort=unknown_key:asc", "offset=x"} {
		_, err = client.Get(env.Ctx(), client.ServiceURL("volumes/detail?"+query), nil, nil)

		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%s: %v", query, err)
	}

	deleteVolume(t, env, client, created.ID)
}

func volumeSummaryList(t *testing.T, env *Env) {
	client := env.Primary().Volume()
	tag := map[string]string{"run": env.Name("summary")}
	first := createAvailableVolume(t, env, client, volumes.CreateOpts{Name: env.Name("first"), Size: 1, Metadata: tag})
	second := createAvailableVolume(t, env, client, volumes.CreateOpts{Name: env.Name("second"), Size: 1, Metadata: tag})
	metadataFilter := url.QueryEscape(`{"run":"` + env.Name("summary") + `"}`)
	var listed struct {
		Volumes []map[string]any `json:"volumes"`
		Links   []map[string]any `json:"volumes_links"`
	}

	_, err := client.Get(env.Ctx(), client.ServiceURL("volumes")+"?metadata="+metadataFilter+"&sort=name:asc",
		&listed, nil)
	require.NoError(t, err)

	require.Len(t, listed.Volumes, 2)
	assert.Equal(t, first.ID, listed.Volumes[0]["id"])
	assert.Equal(t, second.ID, listed.Volumes[1]["id"])
	assert.Len(t, listed.Volumes[0], 3)

	listed.Volumes, listed.Links = nil, nil
	_, err = client.Get(env.Ctx(), client.ServiceURL("volumes")+"?metadata="+metadataFilter+"&sort=name:desc&limit=1",
		&listed, nil)
	require.NoError(t, err)

	require.Len(t, listed.Volumes, 1)
	assert.Equal(t, second.ID, listed.Volumes[0]["id"])
	assert.Len(t, listed.Links, 1)

	listed.Volumes = nil
	_, err = client.Get(env.Ctx(), client.ServiceURL("volumes")+"?name="+url.QueryEscape(env.Name("first")), &listed, nil)
	require.NoError(t, err)

	require.Len(t, listed.Volumes, 1)
	assert.Equal(t, first.ID, listed.Volumes[0]["id"])

	for _, query := range []string{"limit=abc", "offset=x", "sort=unknown_key:asc"} {
		_, err = client.Get(env.Ctx(), client.ServiceURL("volumes")+"?"+query, nil, nil)

		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%s: %v", query, err)
	}

	deleteVolume(t, env, client, first.ID)
	deleteVolume(t, env, client, second.ID)
}

func volumeQuotaSets(t *testing.T, env *Env) {
	client := env.Primary().Volume()
	projectID := env.Primary().ProjectID()
	quotaURL := client.ServiceURL("os-quota-sets", projectID)
	var quotas struct {
		QuotaSet map[string]any `json:"quota_set"`
	}

	_, err := client.Get(env.Ctx(), quotaURL, &quotas, nil)
	require.NoError(t, err)

	assert.Equal(t, projectID, quotas.QuotaSet["id"])
	assert.Contains(t, quotas.QuotaSet, "per_volume_gigabytes")
	assert.Contains(t, quotas.QuotaSet, "groups")

	quotas.QuotaSet = nil
	_, err = client.Get(env.Ctx(), quotaURL+"?usage=True", &quotas, nil)
	require.NoError(t, err)

	assert.Contains(t, quotas.QuotaSet["volumes"], "in_use")
	assert.Contains(t, quotas.QuotaSet["volumes"], "reserved")

	quotas.QuotaSet = nil
	_, err = client.Get(env.Ctx(), quotaURL+"/defaults", &quotas, nil)
	require.NoError(t, err)

	assert.Equal(t, projectID, quotas.QuotaSet["id"])

	_, err = client.Get(env.Ctx(), quotaURL+"?usage=maybe", nil, nil)

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	_, err = client.Get(env.Ctx(), client.ServiceURL("os-quota-sets", absentVolumeResourceID), nil, nil)

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	_, err = client.Put(env.Ctx(), quotaURL, map[string]any{"quota_set": map[string]any{"volumes": 20}}, nil,
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	for _, body := range []map[string]any{
		{"quota_set": map[string]any{"unknown": 1}},
		{"quota_set": map[string]any{"volumes": -2}},
		{"quota_set": map[string]any{}},
	} {
		_, err = client.Put(env.Ctx(), quotaURL, body, nil, &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})

		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v: %v", body, err)
	}

	_, err = client.Delete(env.Ctx(), quotaURL, nil)

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
}

func volumeQueriesAndSources(t *testing.T, env *Env) {
	client := env.Primary().Volume()
	created := createAvailableVolume(t, env, client, volumes.CreateOpts{
		Name: env.Name("volume"), Size: 1, Metadata: map[string]string{"stage": "created", "drop": "me"},
	})
	volumeURL := client.ServiceURL("volumes", created.ID)

	_, err := client.Get(env.Ctx(), volumeURL+"?unknown=1", nil, nil)
	require.NoError(t, err)
	_, err = client.Get(env.Ctx(), volumeURL+"/metadata?unknown=1", nil, nil)
	require.NoError(t, err)

	var updated struct {
		Volume map[string]any `json:"volume"`
	}
	_, err = client.Put(env.Ctx(), volumeURL+"?unknown=1", map[string]any{
		"volume": map[string]any{"name": env.Name("renamed"), "metadata": map[string]string{"stage": "updated"}},
	}, &updated, &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)

	assert.Equal(t, map[string]any{"stage": "updated"}, updated.Volume["metadata"])

	fetched, err := volumes.Get(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, map[string]string{"stage": "updated"}, fetched.Metadata)

	_, err = client.Get(env.Ctx(), client.ServiceURL("os-volume-transfer", absentVolumeResourceID)+"?unknown=1",
		nil, nil)

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	err = volumes.Reserve(env.Ctx(), client, created.ID).ExtractErr()
	require.NoError(t, err)
	for _, force := range []bool{false, true} {
		_, err = snapshots.Create(env.Ctx(), client, snapshots.CreateOpts{
			VolumeID: created.ID, Name: env.Name("attaching"), Force: force,
		}).Extract()

		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "force %t: %v", force, err)
	}
	err = volumes.Unreserve(env.Ctx(), client, created.ID).ExtractErr()
	require.NoError(t, err)

	snapshot := createAvailableSnapshot(t, env, client, created.ID)

	_, err = volumes.Create(env.Ctx(), client, volumes.CreateOpts{
		Name: env.Name("sources"), SnapshotID: snapshot.ID, SourceVolID: created.ID,
	}, nil).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	_, err = volumes.Create(env.Ctx(), client, volumes.CreateOpts{
		Name: env.Name("sources"), Size: 1, SnapshotID: snapshot.ID, SourceVolID: absentVolumeResourceID,
	}, nil).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	err = volumes.Delete(env.Ctx(), client, created.ID, nil).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	_, err = client.Delete(env.Ctx(), volumeURL+"?cascade=maybe", nil)

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	_, err = client.Delete(env.Ctx(), volumeURL+"?cascade=true", nil)
	require.NoError(t, err)
	env.PollUntilGone("cascaded snapshot", func(ctx context.Context) error {
		return snapshots.Get(ctx, client, snapshot.ID).Err
	})
	env.PollUntilGone("cascaded volume", func(ctx context.Context) error {
		return volumes.Get(ctx, client, created.ID).Err
	})
}

func createAvailableSnapshot(
	t *testing.T, env *Env, client *gophercloud.ServiceClient, volumeID string,
) *snapshots.Snapshot {
	t.Helper()
	snapshot, err := snapshots.Create(env.Ctx(), client, snapshots.CreateOpts{
		VolumeID: volumeID, Name: env.Name("snapshot"),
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
	return snapshot
}
