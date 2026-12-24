package volume_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const standardTypeID = "3190e22a-9606-4cf7-b9bd-4eb5af3dc601"

// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/volume/api.py#L1883-L2004
func TestRetypeAcceptsAvailableAndInUseVolumesWithSnapshots(t *testing.T) {
	start := time.Date(2026, time.November, 28, 1, 2, 3, 0, time.UTC)
	now := start
	seed := domain.Volume{
		ID: fixtureID, ProjectID: "project", Size: 1, State: domain.StateInUse, UpdatedAt: start,
		Attachments: []domain.Attachment{{ID: "attachment", VolumeID: fixtureID, ServerID: "server"}},
	}
	id := 64
	service := app.New(seed, func() time.Time { return now }, func() string {
		id++
		return fmt.Sprintf("%08x-0000-4000-8000-000000000000", id)
	})
	snapshot, err := service.CreateSnapshot(seed.ProjectID, seed.ID, app.SnapshotCreateOptions{Force: true})
	require.NoError(t, err)
	require.NoError(t, service.FinishSnapshotCreation(snapshot.ID, false))

	now = start.Add(time.Minute)
	foreignErr := service.Retype("foreign", seed.ID, "__DEFAULT__", false, false, nil)
	missingErr := service.Retype(seed.ProjectID, "missing", "__DEFAULT__", false, false, nil)
	unknownTypeErr := service.Retype(seed.ProjectID, seed.ID, "missing", false, false, nil)
	aliasErr := service.Retype(seed.ProjectID, seed.ID, "default", false, false, nil)
	sameErr := service.Retype(seed.ProjectID, seed.ID, standardTypeID, false, false, nil)
	unchanged, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)

	assert.ErrorIs(t, foreignErr, app.ErrVolumeNotFound)
	assert.ErrorIs(t, missingErr, app.ErrVolumeNotFound)
	assert.ErrorIs(t, unknownTypeErr, app.ErrVolumeTypeNotFound)
	assert.ErrorIs(t, aliasErr, app.ErrVolumeTypeNotFound)
	assert.ErrorIs(t, sameErr, app.ErrRetypeConflict)
	assert.Equal(t, seed, unchanged)

	require.NoError(t, service.Retype(seed.ProjectID, seed.ID, "__DEFAULT__", false, false, nil))
	retyped, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	clone, err := service.CreateFromSnapshot(seed.ProjectID, seed.UserID, snapshot.ID, "", "", 0)
	require.NoError(t, err)
	sameAgainErr := service.Retype(seed.ProjectID, seed.ID, cinderDefaultTypeID, false, false, nil)

	want := seed
	want.TypeID = cinderDefaultTypeID
	want.UpdatedAt = now
	assert.Equal(t, want, retyped)
	assert.Equal(t, "__DEFAULT__", service.VolumeTypeName(retyped.TypeID))
	assert.Equal(t, cinderDefaultTypeID, clone.TypeID)
	assert.ErrorIs(t, sameAgainErr, app.ErrRetypeConflict)

	require.NoError(t, service.Retype(seed.ProjectID, seed.ID, "standard", false, false, nil))
	restored, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, standardTypeID, restored.TypeID)
	assert.Equal(t, domain.StateInUse, restored.State)

	service.Reset()
	reset, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, seed, reset)
}

func TestRetypeRejectsTransitionalStates(t *testing.T) {
	seed := domain.Volume{ID: fixtureID, ProjectID: "project", Size: 1}
	service := app.New(seed, time.Now, func() string { return "00000080-0000-4000-8000-000000000000" })
	creating, err := service.Create(seed.ProjectID, seed.UserID, "", "", 1)
	require.NoError(t, err)
	require.NoError(t, service.StartExtension(seed.ProjectID, seed.ID, 2))

	creatingErr := service.Retype(seed.ProjectID, creating.ID, "__DEFAULT__", false, false, nil)
	extendingErr := service.Retype(seed.ProjectID, seed.ID, "__DEFAULT__", false, false, nil)

	assert.ErrorIs(t, creatingErr, app.ErrRetypeConflict)
	assert.ErrorIs(t, extendingErr, app.ErrRetypeConflict)
}

// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/volume/flows/api/create_volume.py#L397-L430
func TestCreateVolumeSelectsOrInheritsVolumeType(t *testing.T) {
	seed := domain.Volume{ID: fixtureID, ProjectID: "project", Size: 1, State: domain.StateAvailable}
	id := 96
	service := app.New(seed, time.Now, func() string {
		id++
		return fmt.Sprintf("%08x-0000-4000-8000-000000000000", id)
	})

	byName, err := service.CreateVolume(seed.ProjectID, seed.UserID, app.CreateRequest{VolumeType: "__DEFAULT__", Size: 1})
	require.NoError(t, err)
	require.NoError(t, service.CompleteCreation(byName.ID))
	inherited, err := service.CreateVolume(seed.ProjectID, seed.UserID, app.CreateRequest{SourceVolumeID: byName.ID})
	require.NoError(t, err)
	_, otherBackendErr := service.CreateVolume(seed.ProjectID, seed.UserID, app.CreateRequest{
		SourceVolumeID: byName.ID, VolumeType: standardTypeID,
	})
	defaulted, err := service.CreateVolume(seed.ProjectID, seed.UserID, app.CreateRequest{Size: 1})
	require.NoError(t, err)
	_, unknownErr := service.CreateVolume(seed.ProjectID, seed.UserID, app.CreateRequest{VolumeType: "missing", Size: 1})

	assert.Equal(t, cinderDefaultTypeID, byName.TypeID)
	assert.Equal(t, cinderDefaultTypeID, inherited.TypeID)
	assert.ErrorIs(t, otherBackendErr, app.SourceTypeMismatchError{TypeID: standardTypeID, FromVolume: true})
	assert.Equal(t, "standard", service.VolumeTypeName(defaulted.TypeID))
	assert.ErrorIs(t, unknownErr, app.ErrVolumeTypeNotFound)
}
