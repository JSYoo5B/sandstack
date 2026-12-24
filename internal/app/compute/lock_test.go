package compute_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

func TestLockAndUnlockRecordLockState(t *testing.T) {
	start := time.Date(2026, time.November, 25, 1, 2, 3, 0, time.UTC)
	now := start
	fault := &domain.Fault{Code: 500, CreatedAt: start}
	seed := domain.Server{
		ID: "server", ProjectID: "project", UserID: "user", Name: "fixture",
		CreatedAt: start, UpdatedAt: start, LaunchedAt: start, State: domain.StatusShutoff, Fault: fault,
	}
	service := app.New(seed, func() time.Time { return now }, nil)
	read := func() domain.Server {
		t.Helper()
		current, err := service.Get(seed.ProjectID, seed.ID)
		require.NoError(t, err)
		return current.Server
	}

	assert.ErrorIs(t, service.Lock(app.ActionRequest{ProjectID: "foreign"}, seed.ID), app.ErrServerNotFound)
	assert.ErrorIs(t, service.Unlock(app.ActionRequest{ProjectID: seed.ProjectID}, "other"), app.ErrServerNotFound)
	now = start.Add(time.Minute)
	lockErr := service.Lock(app.ActionRequest{ProjectID: seed.ProjectID}, seed.ID)
	now = start.Add(2 * time.Minute)
	repeatErr := service.Lock(app.ActionRequest{ProjectID: seed.ProjectID}, seed.ID)

	require.NoError(t, lockErr)
	require.NoError(t, repeatErr)
	locked := seed
	locked.Locked = true
	locked.LockedBy = app.LockedByOwner
	locked.UpdatedAt = start.Add(time.Minute)
	assert.Equal(t, locked, read())

	now = start.Add(3 * time.Minute)
	unlockErr := service.Unlock(app.ActionRequest{ProjectID: seed.ProjectID}, seed.ID)
	now = start.Add(4 * time.Minute)
	repeatUnlockErr := service.Unlock(app.ActionRequest{ProjectID: seed.ProjectID}, seed.ID)

	require.NoError(t, unlockErr)
	require.NoError(t, repeatUnlockErr)
	unlocked := seed
	unlocked.UpdatedAt = start.Add(4 * time.Minute)
	assert.Equal(t, unlocked, read())

	require.NoError(t, service.Lock(app.ActionRequest{ProjectID: seed.ProjectID}, seed.ID))
	service.Reset()

	assert.Equal(t, seed, read())
}

func TestLockedServerRejectsGuardedChanges(t *testing.T) {
	start := time.Date(2026, time.November, 25, 1, 2, 3, 0, time.UTC)
	seed := domain.Server{
		ID: "server", ProjectID: "project", Name: "fixture", UpdatedAt: start, LaunchedAt: start,
		Metadata: map[string]string{"item": "value"},
	}
	volumes := &recordedAttachments{seededAttachments: seededAttachments{{VolumeID: "volume"}}}
	service := app.New(seed, func() time.Time { return start.Add(time.Minute) }, volumes)
	attachments := app.NewAttachments(service, volumes)
	require.NoError(t, service.Lock(app.ActionRequest{ProjectID: seed.ProjectID}, seed.ID))
	id, project := seed.ID, seed.ProjectID
	owner := app.ActionRequest{ProjectID: project}
	name := "renamed"

	guarded := map[string]error{
		"stop":            service.SetPower(owner, id, false),
		"start":           service.SetPower(owner, id, true),
		"soft reboot":     service.Reboot(owner, id, false),
		"hard reboot":     service.Reboot(owner, id, true),
		"pause":           service.Pause(owner, id),
		"unpause":         service.Unpause(owner, id),
		"suspend":         service.Suspend(owner, id),
		"resume":          service.Resume(owner, id),
		"put metadatum":   service.PutMetadatum(owner, id, "item", "changed"),
		"delete item":     service.DeleteMetadatum(owner, id, "item"),
		"detach attached": attachments.Detach(owner, id, "volume"),
	}
	_, replaceErr := service.ReplaceMetadata(owner, id, map[string]string{})
	_, mergeErr := service.MergeMetadata(owner, id, map[string]string{"other": "value"})
	_, attachErr := attachments.Attach(owner, id, "other")
	missingItemErr := service.DeleteMetadatum(owner, id, "missing")
	missingAttachmentErr := attachments.Detach(owner, id, "missing")
	_, renameErr := service.UpdateName(project, id, &name)

	for action, err := range guarded {
		assert.ErrorIs(t, err, app.ErrServerLocked, action)
	}
	assert.ErrorIs(t, replaceErr, app.ErrServerLocked)
	assert.ErrorIs(t, mergeErr, app.ErrServerLocked)
	assert.ErrorIs(t, attachErr, app.ErrServerLocked)
	assert.ErrorIs(t, missingItemErr, app.ErrServerMetadatumNotFound)
	assert.ErrorIs(t, missingAttachmentErr, errAttachmentMissing)
	assert.NoError(t, renameErr)
	assert.Empty(t, volumes.attached)
	assert.Empty(t, volumes.detached)
	current, err := service.Get(project, id)
	require.NoError(t, err)
	assert.Equal(t, domain.StatusActive, current.Status())
	assert.Equal(t, map[string]string{"item": "value"}, current.Metadata)
	assert.Equal(t, name, current.Name)

	require.NoError(t, service.Unlock(owner, id))
	require.NoError(t, service.Pause(owner, id))
	require.NoError(t, service.PutMetadatum(owner, id, "item", "changed"))
	require.NoError(t, attachments.Detach(owner, id, "volume"))

	paused := domain.StatusPaused
	assert.Len(t, service.List(project, app.ListFilter{Status: &paused}), 1)
	assert.Equal(t, []string{"volume"}, volumes.detached)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L246-L252
func TestAdminActsOnLockedServer(t *testing.T) {
	start := time.Date(2026, time.November, 25, 1, 2, 3, 0, time.UTC)
	seed := domain.Server{
		ID: "server", ProjectID: "project", Name: "fixture", UpdatedAt: start, LaunchedAt: start, Placed: true,
		Metadata: map[string]string{"item": "value"},
	}
	volumes := &recordedAttachments{seededAttachments: seededAttachments{{VolumeID: "volume"}}}
	service := app.New(seed, func() time.Time { return start.Add(time.Minute) }, volumes)
	attachments := app.NewAttachments(service, volumes)
	id := seed.ID
	owner := app.ActionRequest{ProjectID: seed.ProjectID}
	admin := app.ActionRequest{ProjectID: seed.ProjectID, ActorProjectID: "admin-project", Admin: true}
	require.NoError(t, service.Lock(owner, id))

	ownerStop := service.SetPower(owner, id, false)
	adminStop := service.SetPower(admin, id, false)
	adminStart := service.SetPower(admin, id, true)
	adminPause := service.Pause(admin, id)
	adminUnpause := service.Unpause(admin, id)
	adminReboot := service.Reboot(admin, id, true)
	adminPut := service.PutMetadatum(admin, id, "item", "changed")
	_, adminMerge := service.MergeMetadata(admin, id, map[string]string{"other": "value"})
	adminDelete := service.DeleteMetadatum(admin, id, "other")
	adminDetach := attachments.Detach(admin, id, "volume")

	assert.ErrorIs(t, ownerStop, app.ErrServerLocked)
	for action, err := range map[string]error{
		"stop": adminStop, "start": adminStart, "pause": adminPause, "unpause": adminUnpause,
		"reboot": adminReboot, "put metadatum": adminPut, "merge metadata": adminMerge,
		"delete item": adminDelete, "detach": adminDetach,
	} {
		assert.NoError(t, err, action)
	}
	current, err := service.Get(seed.ProjectID, id)
	require.NoError(t, err)
	assert.True(t, current.Locked)
	assert.Equal(t, map[string]string{"item": "changed"}, current.Metadata)
	assert.Equal(t, []string{"volume"}, volumes.detached)
}

func TestLockRecordsWhetherTheOwnerOrAnAdminLocked(t *testing.T) {
	start := time.Date(2026, time.November, 25, 1, 2, 3, 0, time.UTC)
	seed := domain.Server{ID: "server", ProjectID: "project", UserID: "user", CreatedAt: start, UpdatedAt: start, LaunchedAt: start}
	service := app.New(seed, func() time.Time { return start }, nil)
	owner := app.ActionRequest{ProjectID: seed.ProjectID, UserID: "user", RequestID: "req-owner"}
	admin := app.ActionRequest{
		ProjectID: seed.ProjectID, UserID: "admin", RequestID: "req-admin", ActorProjectID: "admin-project",
	}
	lockedBy := func() string {
		t.Helper()
		current, found := service.Owner(seed.ID)
		require.True(t, found)
		return current.LockedBy
	}

	require.NoError(t, service.Lock(owner, seed.ID))
	ownerLock := lockedBy()
	require.NoError(t, service.Lock(admin, seed.ID))
	adminLock := lockedBy()
	require.NoError(t, service.Lock(owner, seed.ID))
	ownerRepeat := lockedBy()
	require.NoError(t, service.Unlock(owner, seed.ID))
	unlocked := lockedBy()

	assert.Equal(t, app.LockedByOwner, ownerLock)
	assert.Equal(t, app.LockedByAdmin, adminLock)
	assert.Equal(t, app.LockedByAdmin, ownerRepeat)
	assert.Empty(t, unlocked)
	recorded, err := service.GetAction(seed.ProjectID, seed.ID, "req-admin")
	require.NoError(t, err)
	assert.Equal(t, "admin-project", recorded.ProjectID)
	assert.Equal(t, "admin", recorded.UserID)
	_, err = service.GetAction(seed.ProjectID, seed.ID, "req-owner")
	require.NoError(t, err)
}

func TestOwnerLooksUpServersInAnyProject(t *testing.T) {
	start := time.Date(2026, time.November, 25, 1, 2, 3, 0, time.UTC)
	seed := domain.Server{ID: "server", ProjectID: "project", UserID: "user", CreatedAt: start, UpdatedAt: start, LaunchedAt: start}
	service := app.New(seed, func() time.Time { return start }, nil)

	found, ok := service.Owner(seed.ID)
	_, missing := service.Owner("missing")

	require.True(t, ok)
	assert.Equal(t, app.ServerOwner{ProjectID: "project", UserID: "user"}, found)
	assert.False(t, missing)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5170-L5216
func TestLockReasonFollowsNova(t *testing.T) {
	seed := domain.Server{ID: "server", ProjectID: "project"}
	service := app.New(seed, time.Now, nil)
	owner := app.ActionRequest{ProjectID: seed.ProjectID}
	admin := app.ActionRequest{ProjectID: seed.ProjectID, ActorProjectID: "other", Admin: true}
	reason := func() string {
		t.Helper()
		current, err := service.Get(seed.ProjectID, seed.ID)
		require.NoError(t, err)
		return current.LockedReason
	}

	require.NoError(t, service.LockWithReason(owner, seed.ID, "first"))
	require.NoError(t, service.LockWithReason(owner, seed.ID, "ignored"))
	ownerRepeat := reason()
	require.NoError(t, service.LockWithReason(admin, seed.ID, ""))
	adminWithout := reason()
	require.NoError(t, service.LockWithReason(admin, seed.ID, "second"))
	adminWith := reason()
	require.NoError(t, service.Unlock(owner, seed.ID))

	assert.Equal(t, "first", ownerRepeat)
	assert.Equal(t, "first", adminWithout)
	assert.Equal(t, "second", adminWith)
	assert.Empty(t, reason())
}
