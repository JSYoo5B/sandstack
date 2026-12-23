package volume

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const staleVolumeID = "8aa96e6a-c21d-46be-a17a-46c2d4421ddf"

func staleVolumeFixture() domain.Volume {
	return domain.Volume{
		ID: staleVolumeID, ProjectID: "donor", UserID: "donor-user",
		State: domain.StateAvailable, Size: 1,
		Metadata:      map[string]string{"state": "initial"},
		AdminMetadata: map[string]string{"private": "initial"},
	}
}

// The control freezes detail only; normal show fields follow Cinder's current view.
// https://github.com/openstack/cinder/blob/60299d2ecc26cf864bb13a51f10cf3944fd549a0/cinder/api/v3/volumes.py#L97-L107
func TestStaleVolumeDetailPreservesSnapshotWhileOtherReadsStayLive(t *testing.T) {
	seed := staleVolumeFixture()
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	service := New(seed, func() time.Time { return now }, nil)
	require.NoError(t, service.SetStaleDetail(seed.ID, true))
	require.NoError(t, service.SetFailed(seed.ID, true))
	metadata := map[string]string{"state": "current"}
	_, err := service.ReplaceVolumeMetadata(seed.ProjectID, seed.ID, metadata)
	require.NoError(t, err)
	metadata["state"] = "input mutation"
	require.NoError(t, service.SetStaleDetail(seed.ID, true))

	frozen, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	live, err := service.Lookup(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	listed := service.List(seed.ProjectID, ListFilter{})
	currentMetadata, err := service.GetVolumeMetadata(seed.ProjectID, seed.ID)
	require.NoError(t, err)

	assert.Equal(t, seed, frozen)
	assert.Equal(t, domain.StateError, live.State)
	assert.Equal(t, now, live.UpdatedAt)
	assert.Equal(t, "current", live.Metadata["state"])
	assert.Equal(t, []domain.Volume{live}, listed)
	assert.Equal(t, map[string]string{"state": "current"}, currentMetadata)

	require.NoError(t, service.SetFailed(seed.ID, false))
	require.NoError(t, service.SetStaleDetail(seed.ID, false))
	require.NoError(t, service.SetStaleDetail(seed.ID, false))
	cleared, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.StateAvailable, cleared.State)
	assert.Equal(t, "current", cleared.Metadata["state"])
	require.NoError(t, service.SetStaleDetail(seed.ID, true))
	require.NoError(t, service.SetFailed(seed.ID, true))
	rearmed, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, cleared, rearmed)
	assert.ErrorIs(t, service.SetStaleDetail("missing", true), ErrVolumeNotFound)
	assert.ErrorIs(t, service.SetStaleDetail("missing", false), ErrVolumeNotFound)
}

func TestStaleVolumeSnapshotOwnsInputAndOutputMaps(t *testing.T) {
	seed := staleVolumeFixture()
	service := New(seed, func() time.Time { return time.Time{} }, nil)
	require.NoError(t, service.SetStaleDetail(seed.ID, true))

	// Exercise capture ownership directly, independently of immutable metadata writers.
	service.volumes[seed.ID].Metadata["state"] = "live mutation"
	service.volumes[seed.ID].AdminMetadata["private"] = "live mutation"
	seed.Metadata["state"] = "seed mutation"
	seed.AdminMetadata["private"] = "seed mutation"
	first, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, "initial", first.Metadata["state"])
	assert.Equal(t, "initial", first.AdminMetadata["private"])

	first.Metadata["state"] = "output mutation"
	first.AdminMetadata["private"] = "output mutation"
	second, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, "initial", second.Metadata["state"])
	assert.Equal(t, "initial", second.AdminMetadata["private"])
}

func TestStaleVolumeDetailChecksOwnershipBeforeOneShotFailure(t *testing.T) {
	seed := staleVolumeFixture()
	service := New(seed, func() time.Time { return time.Time{} }, nil)
	require.NoError(t, service.SetStaleDetail(seed.ID, true))
	require.NoError(t, service.SetFailed(seed.ID, true))
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))

	_, foreignErr := service.Get("foreign", seed.ID)
	_, lookupErr := service.Lookup(seed.ProjectID, seed.ID)
	listed := service.List(seed.ProjectID, ListFilter{})
	_, firstErr := service.Get(seed.ProjectID, seed.ID)
	frozen, secondErr := service.Get(seed.ProjectID, seed.ID)

	assert.ErrorIs(t, foreignErr, ErrVolumeNotFound)
	assert.NoError(t, lookupErr)
	require.Len(t, listed, 1)
	assert.Equal(t, domain.StateError, listed[0].State)
	assert.ErrorIs(t, firstErr, ErrDetailUnavailable)
	assert.NoError(t, secondErr)
	assert.Equal(t, seed, frozen)
}

func TestDeletingOrResettingVolumeClearsStaleDetail(t *testing.T) {
	seed := staleVolumeFixture()
	const reusableID = "8593c006-d628-4ebe-bc2f-2ccd86f27d9d"
	service := New(seed, func() time.Time { return time.Time{} }, func() string { return reusableID })
	created, err := service.Create(seed.ProjectID, seed.UserID, "old", "", 1)
	require.NoError(t, err)
	require.NoError(t, service.CompleteCreation(created.ID))
	require.NoError(t, service.SetStaleDetail(created.ID, true))
	require.NoError(t, service.Delete(seed.ProjectID, created.ID))
	replacement, err := service.Create(seed.ProjectID, seed.UserID, "replacement", "", 2)
	require.NoError(t, err)
	require.Equal(t, created.ID, replacement.ID)
	got, err := service.Get(seed.ProjectID, replacement.ID)
	require.NoError(t, err)
	assert.Equal(t, replacement, got)

	require.NoError(t, service.SetFailed(seed.ID, true))
	require.NoError(t, service.SetStaleDetail(seed.ID, true))
	service.Reset()
	reset, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, seed, reset)
	assert.ErrorIs(t, service.SetStaleDetail(replacement.ID, false), ErrVolumeNotFound)
}

func TestAcceptingVolumeTransferClearsPreviousOwnersStaleDetail(t *testing.T) {
	seed := staleVolumeFixture()
	const transferID = "8593c006-d628-4ebe-bc2f-2ccd86f27d9d"
	service := New(seed, func() time.Time { return time.Time{} }, func() string { return transferID })
	service.WithTransferKeys(func() string { return "proof" })
	require.NoError(t, service.SetStaleDetail(seed.ID, true))
	created, err := service.CreateTransfer(seed.ProjectID, seed.ID, nil, false, false)
	require.NoError(t, err)
	_, err = service.AcceptTransfer("receiver", "receiver-user", created.Transfer.ID, created.AuthKey, false)
	require.NoError(t, err)

	_, oldOwnerErr := service.Get(seed.ProjectID, seed.ID)
	current, err := service.Get("receiver", seed.ID)
	require.NoError(t, err)
	assert.ErrorIs(t, oldOwnerErr, ErrVolumeNotFound)
	assert.Equal(t, "receiver", current.ProjectID)
	assert.Equal(t, "receiver-user", current.UserID)
	assert.Equal(t, domain.StateAvailable, current.State)
	assert.Empty(t, service.staleDetails)
}
