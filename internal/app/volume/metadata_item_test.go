package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func TestDeleteVolumeMetadataKeyRemovesOnlyThatKey(t *testing.T) {
	now := time.Date(2026, time.December, 3, 12, 0, 0, 0, time.UTC)
	seed := domain.Volume{
		ID: fixtureID, ProjectID: "project", State: domain.StateInUse, UpdatedAt: now.Add(-time.Hour),
		Attachments: []domain.Attachment{{ID: "attachment", VolumeID: fixtureID, ServerID: "server"}},
		Metadata:    map[string]string{"team/owner": "storage", "stage": "ready"},
	}
	service := app.New(seed, func() time.Time { return now }, func() string { return createdID })
	baseline, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	listedBefore := service.List(seed.ProjectID, app.ListFilter{})
	require.Len(t, listedBefore, 1)

	err = service.DeleteVolumeMetadataKey(seed.ProjectID, seed.ID, "team/owner")

	require.NoError(t, err)
	want := baseline
	want.Metadata = map[string]string{"stage": "ready"}
	read, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, want, read)
	metadata, err := service.GetVolumeMetadata(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, want.Metadata, metadata)
	assert.Equal(t, map[string]string{"team/owner": "storage", "stage": "ready"}, listedBefore[0].Metadata)
}

func TestDeleteVolumeMetadataKeyReportsMissingVolumeAndKey(t *testing.T) {
	seed := domain.Volume{ID: fixtureID, ProjectID: "project", Metadata: map[string]string{"stage": "ready"}}
	service := app.New(seed, time.Now, func() string { return createdID })

	missingKey := service.DeleteVolumeMetadataKey(seed.ProjectID, seed.ID, "absent")
	foreign := service.DeleteVolumeMetadataKey("foreign", seed.ID, "stage")
	missingVolume := service.DeleteVolumeMetadataKey(seed.ProjectID, "missing", "stage")

	assert.ErrorIs(t, missingKey, app.ErrMetadataKeyNotFound)
	assert.ErrorIs(t, foreign, app.ErrVolumeNotFound)
	assert.ErrorIs(t, missingVolume, app.ErrVolumeNotFound)
	metadata, err := service.GetVolumeMetadata(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"stage": "ready"}, metadata)
}

func TestDeleteSnapshotMetadataKeyRemovesOnlyThatKey(t *testing.T) {
	now := time.Date(2026, time.December, 3, 12, 0, 0, 0, time.UTC)
	seed := domain.Volume{ID: fixtureID, ProjectID: "project", Size: 5}
	service := app.New(seed, func() time.Time { return now }, func() string { return createdID })
	created, err := service.CreateSnapshot(seed.ProjectID, seed.ID, app.SnapshotCreateOptions{
		Name: "checkpoint", Metadata: map[string]string{"stage": "ready", "obsolete": "remove"},
	})
	require.NoError(t, err)
	require.NoError(t, service.FinishSnapshotCreation(created.ID, false))
	baseline, err := service.GetSnapshot(seed.ProjectID, created.ID)
	require.NoError(t, err)
	listedBefore := service.ListSnapshots(seed.ProjectID)
	require.Len(t, listedBefore, 1)

	err = service.DeleteSnapshotMetadataKey(seed.ProjectID, created.ID, "obsolete")

	require.NoError(t, err)
	want := baseline
	want.Metadata = map[string]string{"stage": "ready"}
	read, err := service.GetSnapshot(seed.ProjectID, created.ID)
	require.NoError(t, err)
	assert.Equal(t, want, read)
	assert.Equal(t, map[string]string{"stage": "ready", "obsolete": "remove"}, listedBefore[0].Metadata)
	assert.ErrorIs(t, service.DeleteSnapshotMetadataKey(seed.ProjectID, created.ID, "obsolete"),
		app.ErrMetadataKeyNotFound)
	assert.ErrorIs(t, service.DeleteSnapshotMetadataKey("foreign", created.ID, "stage"), app.ErrSnapshotNotFound)
	assert.ErrorIs(t, service.DeleteSnapshotMetadataKey(seed.ProjectID, "missing", "stage"), app.ErrSnapshotNotFound)
}
