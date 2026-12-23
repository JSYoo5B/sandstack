package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const legacyInstanceID = "6f1d3f5c-8f47-4c4e-9c79-4f5c1f0d8a21"

func newAttachActionService(t *testing.T, seed domain.Volume, now *time.Time, ids ...string) *app.Service {
	t.Helper()
	return app.New(seed, func() time.Time { return *now }, func() string {
		require.NotEmpty(t, ids)
		id := ids[0]
		ids = ids[1:]
		return id
	})
}

func TestVolumeActionsReserveAttachAndDetachVolume(t *testing.T) {
	start := time.Date(2026, time.December, 3, 9, 0, 0, 0, time.UTC)
	now := start
	seed := domain.Volume{ID: fixtureID, ProjectID: "project", State: domain.StateAvailable}
	service := newAttachActionService(t, seed, &now, createdID)
	read := func() domain.Volume {
		t.Helper()
		volume, err := service.Get(seed.ProjectID, seed.ID)
		require.NoError(t, err)
		return volume
	}

	require.NoError(t, service.Reserve(seed.ProjectID, seed.ID))
	reserved := read()
	now = start.Add(time.Minute)
	attachment, err := service.LegacyAttach(seed.ProjectID, seed.ID, app.AttachRequest{
		InstanceUUID: legacyInstanceID, MountPoint: "/dev/vdc", Mode: app.AttachModeReadWrite,
	})
	require.NoError(t, err)
	attached := read()
	now = start.Add(2 * time.Minute)
	require.NoError(t, service.BeginDetaching(seed.ProjectID, seed.ID))
	detaching := read()
	require.NoError(t, service.RollDetaching(seed.ProjectID, seed.ID))
	rolledBack := read()
	require.NoError(t, service.BeginDetaching(seed.ProjectID, seed.ID))
	now = start.Add(3 * time.Minute)
	require.NoError(t, service.LegacyDetach(seed.ProjectID, seed.ID, attachment.ID))
	detached := read()

	assert.Equal(t, domain.StateAttaching, reserved.State)
	assert.Equal(t, start, reserved.UpdatedAt)
	assert.Equal(t, domain.Attachment{
		ID: createdID, VolumeID: seed.ID, ServerID: legacyInstanceID, Device: "/dev/vdc",
		Mode: app.AttachModeReadWrite, Legacy: true, Status: domain.AttachStatusAttached, AttachedAt: start.Add(time.Minute),
	}, attachment)
	assert.Equal(t, domain.StateInUse, attached.State)
	assert.Equal(t, attachment, attached.Attachments[0])
	assert.Equal(t, map[string]string{"readonly": "False", "attached_mode": "rw"}, attached.AdminMetadata)
	assert.Equal(t, domain.StateDetaching, detaching.State)
	assert.Equal(t, []domain.Attachment{attachment}, detaching.Attachments)
	assert.Equal(t, domain.StateInUse, rolledBack.State)
	assert.Equal(t, domain.StateAvailable, detached.State)
	assert.Empty(t, detached.Attachments)
	assert.Equal(t, map[string]string{"readonly": "False"}, detached.AdminMetadata)
	assert.Equal(t, start.Add(3*time.Minute), detached.UpdatedAt)
}

func TestVolumeActionsRejectInvalidStatesAndModes(t *testing.T) {
	now := time.Date(2026, time.December, 3, 9, 0, 0, 0, time.UTC)
	seed := domain.Volume{
		ID: fixtureID, ProjectID: "project", State: domain.StateAvailable,
		AdminMetadata: map[string]string{"readonly": "True"},
	}
	service := newAttachActionService(t, seed, &now, createdID)
	request := app.AttachRequest{HostName: "Bare Metal_01.", MountPoint: "/mnt/data", Mode: app.AttachModeReadWrite}

	_, modeErr := service.LegacyAttach(seed.ProjectID, seed.ID, request)
	beginErr := service.BeginDetaching(seed.ProjectID, seed.ID)
	request.Mode = app.AttachModeReadOnly
	attachment, attachErr := service.LegacyAttach(seed.ProjectID, seed.ID, request)
	repeated, repeatErr := service.LegacyAttach(seed.ProjectID, seed.ID, request)
	_, otherErr := service.LegacyAttach(seed.ProjectID, seed.ID, app.AttachRequest{
		InstanceUUID: legacyInstanceID, MountPoint: "/dev/vdb", Mode: app.AttachModeReadOnly,
	})
	reserveErr := service.Reserve(seed.ProjectID, seed.ID)
	unreserveErr := service.Unreserve(seed.ProjectID, seed.ID)
	unknownErr := service.LegacyDetach(seed.ProjectID, seed.ID, "00000000-0000-4000-8000-000000000000")
	foreignErr := service.Reserve("foreign", seed.ID)
	inUse, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)

	assert.EqualError(t, modeErr, "Invalid attaching mode 'rw' for volume "+fixtureID+".")
	assert.ErrorIs(t, beginErr, app.ErrBeginDetachingState)
	require.NoError(t, attachErr)
	assert.Equal(t, "bare-metal-01", attachment.HostName)
	assert.Empty(t, attachment.ServerID)
	require.NoError(t, repeatErr)
	assert.Equal(t, attachment, repeated)
	assert.ErrorIs(t, otherErr, app.ErrVolumeAlreadyAttached)
	assert.EqualError(t, reserveErr, "Volume status must be available to reserve, but the status is in-use.")
	assert.NoError(t, unreserveErr)
	assert.Equal(t, app.ComputeAttachmentError{}, unknownErr)
	assert.ErrorIs(t, foreignErr, app.ErrVolumeNotFound)
	assert.Equal(t, domain.StateInUse, inUse.State)
	assert.Equal(t, map[string]string{"readonly": "True", "attached_mode": "ro"}, inUse.AdminMetadata)
}

func TestVolumeActionsKeepComputeAttachmentsWithCompute(t *testing.T) {
	now := time.Date(2026, time.December, 3, 9, 0, 0, 0, time.UTC)
	seed := domain.Volume{ID: fixtureID, ProjectID: "project", State: domain.StateAvailable}
	service := newAttachActionService(t, seed, &now, createdID, "00000003-0000-4000-8000-000000000000")

	computeAttachment, err := service.Attach(seed.ProjectID, "server", seed.ID, "")
	require.NoError(t, err)
	detachErr := service.LegacyDetach(seed.ProjectID, seed.ID, "")
	byIDErr := service.LegacyDetach(seed.ProjectID, seed.ID, computeAttachment.ID)
	require.NoError(t, service.BeginDetaching(seed.ProjectID, seed.ID))
	require.NoError(t, service.RollDetaching(seed.ProjectID, seed.ID))
	require.NoError(t, service.Detach(seed.ProjectID, "server", seed.ID))
	legacy, err := service.LegacyAttach(seed.ProjectID, seed.ID, app.AttachRequest{
		InstanceUUID: "server", MountPoint: "/dev/vdb", Mode: app.AttachModeReadWrite,
	})
	require.NoError(t, err)
	_, novaGetErr := service.GetAttachment(seed.ProjectID, "server", seed.ID)
	novaList := service.ListAttachments(seed.ProjectID, "server")
	novaDetachErr := service.Detach(seed.ProjectID, "server", seed.ID)
	_, novaAttachErr := service.Attach(seed.ProjectID, "server", seed.ID, "")

	assert.Equal(t, app.ComputeAttachmentError{ServerID: "server"}, detachErr)
	assert.EqualError(t, detachErr, "Detach volume from instance server using the Compute API")
	assert.Equal(t, app.ComputeAttachmentError{ServerID: "server"}, byIDErr)
	assert.True(t, legacy.Legacy)
	assert.ErrorIs(t, novaGetErr, app.ErrAttachmentNotFound)
	assert.Empty(t, novaList)
	assert.ErrorIs(t, novaDetachErr, app.ErrAttachmentNotFound)
	assert.ErrorIs(t, novaAttachErr, app.ErrVolumeStateConflict)
}

func TestVolumeActionsDetachWithoutAttachmentAndMismatchedVolume(t *testing.T) {
	now := time.Date(2026, time.December, 3, 9, 0, 0, 0, time.UTC)
	seed := domain.Volume{ID: fixtureID, ProjectID: "project", State: domain.StateAvailable}
	other := "00000004-0000-4000-8000-000000000000"
	service := newAttachActionService(t, seed, &now, other, createdID)
	created, err := service.Create(seed.ProjectID, "user", "other", "", 1)
	require.NoError(t, err)
	require.NoError(t, service.CompleteCreation(created.ID))
	attachment, err := service.LegacyAttach(seed.ProjectID, created.ID, app.AttachRequest{
		HostName: "host", MountPoint: "/dev/vdb", Mode: app.AttachModeReadWrite,
	})
	require.NoError(t, err)
	require.NoError(t, service.Reserve(seed.ProjectID, seed.ID))

	mismatchErr := service.LegacyDetach(seed.ProjectID, seed.ID, attachment.ID)
	detachErr := service.LegacyDetach(seed.ProjectID, seed.ID, "")
	stateErr := service.SetFailed(created.ID, true)
	require.NoError(t, service.BeginDetaching(seed.ProjectID, created.ID))
	detachingErr := service.SetFailed(created.ID, true)
	volume, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)

	assert.ErrorIs(t, mismatchErr, app.ErrMismatchedAttachment)
	assert.NoError(t, detachErr)
	assert.Equal(t, domain.StateAvailable, volume.State)
	assert.ErrorIs(t, stateErr, app.ErrVolumeStateConflict)
	assert.ErrorIs(t, detachingErr, app.ErrVolumeStateConflict)
}

func TestVolumeActionsDetachFollowsAttachmentsUnlessAnOperationIsPending(t *testing.T) {
	now := time.Date(2026, time.December, 3, 9, 0, 0, 0, time.UTC)
	for state, expected := range map[domain.State]domain.State{
		domain.StateError:     domain.StateAvailable,
		domain.StateExtending: domain.StateExtending,
	} {
		seed := domain.Volume{ID: fixtureID, ProjectID: "project", State: state}
		service := newAttachActionService(t, seed, &now)

		detachErr := service.LegacyDetach(seed.ProjectID, seed.ID, "")
		volume, err := service.Get(seed.ProjectID, seed.ID)
		require.NoError(t, err)

		assert.Equal(t, expected, volume.State, state)
		assert.Equal(t, state != expected, detachErr == nil, state)
	}

	seed := domain.Volume{ID: fixtureID, ProjectID: "project", State: domain.StateError,
		Attachments: []domain.Attachment{{ID: createdID, VolumeID: fixtureID, Legacy: true,
			Status: domain.AttachStatusAttached}}}
	service := newAttachActionService(t, seed, &now)
	service.Reset()

	require.NoError(t, service.LegacyDetach(seed.ProjectID, seed.ID, createdID))
	volume, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)

	assert.Equal(t, domain.StateAvailable, volume.State)
	assert.Empty(t, volume.Attachments)
}

func TestVolumeActionsMigratingVolumeAcceptsAnotherAttachment(t *testing.T) {
	now := time.Date(2026, time.December, 3, 9, 0, 0, 0, time.UTC)
	seed := domain.Volume{ID: fixtureID, ProjectID: "project", State: domain.StateAvailable,
		MigrationStatus: "target:source"}
	service := newAttachActionService(t, seed, &now, createdID, "00000004-0000-4000-8000-000000000000")

	for _, host := range []string{"first", "second"} {
		_, err := service.LegacyAttach(seed.ProjectID, seed.ID, app.AttachRequest{
			HostName: host, MountPoint: "/dev/vdb", Mode: app.AttachModeReadWrite,
		})
		require.NoError(t, err)
	}
	volume, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)

	assert.Len(t, volume.Attachments, 2)
}
