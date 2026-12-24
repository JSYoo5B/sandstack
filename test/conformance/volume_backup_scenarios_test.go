package conformance

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/backups"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func volumeBackups(t *testing.T, env *Env) {
	client := env.Primary().Volume()
	ctx := env.Ctx()
	source := createAvailableVolume(t, env, client, volumes.CreateOpts{
		Name: env.Name("source"), Size: 1, Metadata: map[string]string{"purpose": "backup"},
	})
	full := createAvailableBackup(t, env, client, backups.CreateOpts{
		VolumeID: source.ID, Name: env.Name("full"), Description: "conformance backup",
	})
	incremental := createAvailableBackup(t, env, client, backups.CreateOpts{
		VolumeID: source.ID, Name: env.Name("incremental"), Incremental: true,
	})

	assert.True(t, incremental.IsIncremental)

	parent, err := backups.Get(ctx, client, full.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, 1, parent.Size)
	assert.Equal(t, source.ID, parent.VolumeID)
	assert.True(t, parent.HasDependentBackups)

	pages, err := backups.List(client, backups.ListOpts{VolumeID: source.ID}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := backups.ExtractBackups(pages)
	require.NoError(t, err)

	require.Len(t, listed, 2)
	assert.ElementsMatch(t, []string{full.ID, incremental.ID}, []string{listed[0].ID, listed[1].ID})
	assertStatusCode(t, backups.Delete(ctx, client, full.ID).ExtractErr(), http.StatusBadRequest)
	assertStatusCode(t, backups.Get(ctx, env.Alt().Volume(), full.ID).Err, http.StatusNotFound)

	restored, err := backups.RestoreFromBackup(ctx, client, full.ID, backups.RestoreOpts{
		Name: env.Name("restored"),
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("restored volume "+restored.VolumeID, func(ctx context.Context) error {
		if err := volumes.Delete(ctx, client, restored.VolumeID, nil).ExtractErr(); err != nil {
			return err
		}
		return waitUntilGone(ctx, func(ctx context.Context) error {
			return volumes.Get(ctx, client, restored.VolumeID).Err
		})
	})
	env.Complete(BackupRestore, full.ID)
	env.Poll("restored volume", func(ctx context.Context) error {
		return volumes.WaitForStatus(ctx, client, restored.VolumeID, "available")
	})
	env.Poll("available backup after the restore", func(ctx context.Context) error {
		return waitForBackup(ctx, client, full.ID)
	})
	volume, err := volumes.Get(ctx, client, restored.VolumeID).Extract()
	require.NoError(t, err)

	assert.Equal(t, full.ID, restored.BackupID)
	assert.Equal(t, env.Name("restored"), volume.Name)
	assert.Equal(t, 1, volume.Size)
	assert.Equal(t, "backup", volume.Metadata["purpose"])

	for _, id := range []string{incremental.ID, full.ID} {
		require.NoError(t, backups.Delete(ctx, client, id).ExtractErr())
		env.PollUntilGone("deleted backup", func(ctx context.Context) error {
			return backups.Get(ctx, client, id).Err
		})
	}
}

func volumeUploadImage(t *testing.T, env *Env) {
	client := env.Primary().Volume()
	imageClient := env.Primary().Image()
	ctx := env.Ctx()
	source := createAvailableVolume(t, env, client, volumes.CreateOpts{Name: env.Name("source"), Size: 1})
	require.NoError(t, volumes.SetImageMetadata(ctx, client, source.ID, volumes.ImageMetadataOpts{
		Metadata: map[string]string{"sscf_origin": "volume"},
	}).Err)

	uploaded, err := volumes.UploadImage(ctx, client, source.ID, volumes.UploadImageOpts{
		ImageName: env.Name("image"), DiskFormat: "raw", ContainerFormat: "bare",
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("image "+uploaded.ImageID, func(ctx context.Context) error {
		return images.Delete(ctx, imageClient, uploaded.ImageID).ExtractErr()
	})

	assert.Equal(t, "uploading", uploaded.Status)
	assert.Equal(t, env.Name("image"), uploaded.ImageName)

	env.Poll("uploaded image", func(ctx context.Context) error {
		return waitForImage(ctx, imageClient, uploaded.ImageID)
	})
	env.Poll("available volume after the upload", func(ctx context.Context) error {
		return volumes.WaitForStatus(ctx, client, source.ID, "available")
	})
	image, err := images.Get(ctx, imageClient, uploaded.ImageID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "raw", image.DiskFormat)
	assert.Equal(t, "volume", image.Properties["sscf_origin"])

	_, err = volumes.UploadImage(ctx, client, absentVolumeResourceID, volumes.UploadImageOpts{
		ImageName: env.Name("absent"), DiskFormat: "raw", ContainerFormat: "bare",
	}).Extract()

	assertStatusCode(t, err, http.StatusNotFound)
}

func createAvailableBackup(
	t *testing.T, env *Env, client *gophercloud.ServiceClient, opts backups.CreateOpts,
) *backups.Backup {
	t.Helper()
	created, err := backups.Create(env.Ctx(), client, opts).Extract()
	require.NoError(t, err)
	env.Cleanup("backup "+created.ID, func(ctx context.Context) error {
		if err := backups.Delete(ctx, client, created.ID).ExtractErr(); err != nil {
			return err
		}
		return waitUntilGone(ctx, func(ctx context.Context) error {
			return backups.Get(ctx, client, created.ID).Err
		})
	})

	env.Complete(BackupCreate, created.ID)
	env.Poll("available backup", func(ctx context.Context) error {
		return waitForBackup(ctx, client, created.ID)
	})
	available, err := backups.Get(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)
	return available
}

func waitForBackup(ctx context.Context, client *gophercloud.ServiceClient, id string) error {
	return gophercloud.WaitFor(ctx, func(ctx context.Context) (bool, error) {
		backup, err := backups.Get(ctx, client, id).Extract()
		if err != nil {
			return false, err
		}
		if backup.Status == "error" {
			return false, fmt.Errorf("backup %s failed: %s", id, backup.FailReason)
		}
		return backup.Status == "available", nil
	})
}
