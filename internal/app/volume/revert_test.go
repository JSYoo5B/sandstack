package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	olderSnapshotID  = "00000011-0000-4000-8000-000000000000"
	latestSnapshotID = "00000012-0000-4000-8000-000000000000"
	tiedSnapshotID   = "00000013-0000-4000-8000-000000000000"
)

type revertFixture struct {
	service *app.Service
	seed    domain.Volume
	now     *time.Time
	start   time.Time
}

func newRevertFixture(t *testing.T, ids ...string) revertFixture {
	t.Helper()
	start := time.Date(2026, time.December, 4, 9, 0, 0, 0, time.UTC)
	now := start
	seed := domain.Volume{
		ID: fixtureID, ProjectID: "project", Size: 1, State: domain.StateAvailable,
		Metadata: map[string]string{"stage": "seed"}, CreatedAt: start, UpdatedAt: start,
	}
	return revertFixture{
		service: newAttachActionService(t, seed, &now, ids...),
		seed:    seed,
		now:     &now,
		start:   start,
	}
}

func (f revertFixture) snapshot(t *testing.T, at time.Time, complete bool) domain.Snapshot {
	t.Helper()
	*f.now = at
	snapshot, err := f.service.CreateSnapshot(f.seed.ProjectID, f.seed.ID, app.SnapshotCreateOptions{})
	require.NoError(t, err)
	if complete {
		require.NoError(t, f.service.FinishSnapshotCreation(snapshot.ID, false))
	}
	return snapshot
}

func (f revertFixture) volume(t *testing.T) domain.Volume {
	t.Helper()
	volume, err := f.service.Lookup(f.seed.ProjectID, f.seed.ID)
	require.NoError(t, err)
	return volume
}

func (f revertFixture) readSnapshot(t *testing.T, id string) domain.Snapshot {
	t.Helper()
	snapshot, err := f.service.GetSnapshot(f.seed.ProjectID, id)
	require.NoError(t, err)
	return snapshot
}

func TestRevertToSnapshotCompletesForTheLatestSnapshot(t *testing.T) {
	fixture := newRevertFixture(t, olderSnapshotID, latestSnapshotID)
	fixture.snapshot(t, fixture.start.Add(time.Minute), true)
	latest := fixture.snapshot(t, fixture.start.Add(2*time.Minute), true)
	snapshotBefore := fixture.readSnapshot(t, latest.ID)
	revertedAt := fixture.start.Add(time.Hour)
	*fixture.now = revertedAt

	err := fixture.service.RevertToSnapshot(fixture.seed.ProjectID, fixture.seed.ID, &latest.ID)

	require.NoError(t, err)
	volume := fixture.volume(t)
	assert.Equal(t, domain.StateAvailable, volume.State)
	assert.Equal(t, revertedAt, volume.UpdatedAt)
	assert.Equal(t, fixture.seed.Size, volume.Size)
	assert.Equal(t, fixture.seed.Metadata, volume.Metadata)
	snapshot := fixture.readSnapshot(t, latest.ID)
	assert.Equal(t, domain.StateAvailable, snapshot.State)
	assert.Equal(t, revertedAt, snapshot.UpdatedAt)
	snapshotBefore.UpdatedAt = revertedAt
	assert.Equal(t, snapshotBefore, snapshot)
}

func TestRevertToSnapshotRejectsRequestsInCinderOrder(t *testing.T) {
	older := olderSnapshotID
	latest := latestSnapshotID
	missing := "missing"

	for _, test := range []struct {
		name       string
		prepare    func(t *testing.T, fixture revertFixture)
		projectID  string
		volumeID   string
		snapshotID *string
		want       error
	}{
		{
			name:       "unknown volume",
			volumeID:   "missing",
			snapshotID: &latest,
			want:       app.ErrVolumeNotFound,
		},
		{
			name:       "foreign project",
			projectID:  "other",
			snapshotID: &latest,
			want:       app.ErrVolumeNotFound,
		},
		{
			name:       "no snapshots",
			snapshotID: &missing,
			want:       app.ErrVolumeHasNoSnapshots,
		},
		{
			name: "missing snapshot ID",
			prepare: func(t *testing.T, fixture revertFixture) {
				fixture.snapshot(t, fixture.start.Add(time.Minute), true)
			},
			want: app.ErrSnapshotNotLatest,
		},
		{
			name: "older snapshot",
			prepare: func(t *testing.T, fixture revertFixture) {
				fixture.snapshot(t, fixture.start.Add(time.Minute), true)
				fixture.snapshot(t, fixture.start.Add(2*time.Minute), true)
			},
			snapshotID: &older,
			want:       app.ErrSnapshotNotLatest,
		},
		{
			name: "size mismatch before state checks",
			prepare: func(t *testing.T, fixture revertFixture) {
				fixture.snapshot(t, fixture.start.Add(time.Minute), true)
				fixture.snapshot(t, fixture.start.Add(2*time.Minute), false)
				require.NoError(t, fixture.service.StartExtension(fixture.seed.ProjectID, fixture.seed.ID, 2))
				require.NoError(t, fixture.service.FinishExtension(fixture.seed.ID, false))
				require.NoError(t, fixture.service.SetFailed(fixture.seed.ID, true))
			},
			snapshotID: &latest,
			want:       app.ErrRevertSizeMismatch,
		},
		{
			name: "volume not available before snapshot state",
			prepare: func(t *testing.T, fixture revertFixture) {
				fixture.snapshot(t, fixture.start.Add(time.Minute), true)
				fixture.snapshot(t, fixture.start.Add(2*time.Minute), false)
				require.NoError(t, fixture.service.SetFailed(fixture.seed.ID, true))
			},
			snapshotID: &latest,
			want:       app.ErrVolumeStateConflict,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newRevertFixture(t, olderSnapshotID, latestSnapshotID)
			if test.prepare != nil {
				test.prepare(t, fixture)
			}
			projectID, volumeID := fixture.seed.ProjectID, fixture.seed.ID
			if test.projectID != "" {
				projectID = test.projectID
			}
			if test.volumeID != "" {
				volumeID = test.volumeID
			}
			before := fixture.volume(t)
			snapshotsBefore := fixture.service.ListSnapshots(fixture.seed.ProjectID)
			*fixture.now = fixture.start.Add(time.Hour)

			err := fixture.service.RevertToSnapshot(projectID, volumeID, test.snapshotID)

			assert.ErrorIs(t, err, test.want)
			assert.Equal(t, before, fixture.volume(t))
			assert.Equal(t, snapshotsBefore, fixture.service.ListSnapshots(fixture.seed.ProjectID))
		})
	}
}

func TestRevertToSnapshotLeavesTheVolumeRevertingWhenTheSnapshotIsNotAvailable(t *testing.T) {
	for _, test := range []struct {
		name   string
		finish func(t *testing.T, service *app.Service, snapshotID string)
		state  domain.State
	}{
		{name: "creating", state: domain.StateCreating},
		{
			name: "error",
			finish: func(t *testing.T, service *app.Service, snapshotID string) {
				require.NoError(t, service.FinishSnapshotCreation(snapshotID, true))
			},
			state: domain.StateError,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newRevertFixture(t, olderSnapshotID, latestSnapshotID, "message-id", "request-id")
			fixture.snapshot(t, fixture.start.Add(time.Minute), true)
			latest := fixture.snapshot(t, fixture.start.Add(2*time.Minute), false)
			if test.finish != nil {
				test.finish(t, fixture.service, latest.ID)
			}
			snapshotBefore := fixture.readSnapshot(t, latest.ID)
			revertedAt := fixture.start.Add(time.Hour)
			*fixture.now = revertedAt

			err := fixture.service.RevertToSnapshot(fixture.seed.ProjectID, fixture.seed.ID, &latest.ID)
			retry := fixture.service.RevertToSnapshot(fixture.seed.ProjectID, fixture.seed.ID, &latest.ID)
			deleteErr := fixture.service.Delete(fixture.seed.ProjectID, fixture.seed.ID)
			_, snapshotErr := fixture.service.CreateSnapshot(fixture.seed.ProjectID, fixture.seed.ID,
				app.SnapshotCreateOptions{Force: true})
			faultErr := fixture.service.SetFailed(fixture.seed.ID, true)
			clearErr := fixture.service.SetFailed(fixture.seed.ID, false)

			assert.ErrorIs(t, err, app.ErrSnapshotStateConflict)
			assert.ErrorIs(t, retry, app.ErrVolumeStateConflict)
			assert.ErrorIs(t, deleteErr, app.ErrVolumeHasSnapshots)
			assert.ErrorIs(t, snapshotErr, app.ErrVolumeStateConflict)
			assert.NoError(t, faultErr)
			assert.NoError(t, clearErr)
			volume := fixture.volume(t)
			assert.Equal(t, domain.StateReverting, volume.State)
			assert.Equal(t, revertedAt, volume.UpdatedAt)
			snapshot := fixture.readSnapshot(t, latest.ID)
			assert.Equal(t, test.state, snapshot.State)
			assert.Equal(t, snapshotBefore, snapshot)
		})
	}
}

func TestRevertToSnapshotPicksTheHighestIDAmongTiedLatestSnapshots(t *testing.T) {
	fixture := newRevertFixture(t, tiedSnapshotID, latestSnapshotID, olderSnapshotID)
	at := fixture.start.Add(time.Minute)
	for range 3 {
		fixture.snapshot(t, at, true)
	}
	lower := latestSnapshotID

	lowerErr := fixture.service.RevertToSnapshot(fixture.seed.ProjectID, fixture.seed.ID, &lower)
	highest := tiedSnapshotID
	highestErr := fixture.service.RevertToSnapshot(fixture.seed.ProjectID, fixture.seed.ID, &highest)

	assert.ErrorIs(t, lowerErr, app.ErrSnapshotNotLatest)
	assert.NoError(t, highestErr)
}

func TestRevertToSnapshotIgnoresOtherVolumesSnapshots(t *testing.T) {
	fixture := newRevertFixture(t, createdID, olderSnapshotID, latestSnapshotID)
	other, err := fixture.service.Create(fixture.seed.ProjectID, "user", "other", "", 1)
	require.NoError(t, err)
	require.NoError(t, fixture.service.CompleteCreation(other.ID))
	own := fixture.snapshot(t, fixture.start.Add(time.Minute), true)
	*fixture.now = fixture.start.Add(2 * time.Minute)
	foreign, err := fixture.service.CreateSnapshot(fixture.seed.ProjectID, other.ID, app.SnapshotCreateOptions{})
	require.NoError(t, err)

	foreignErr := fixture.service.RevertToSnapshot(fixture.seed.ProjectID, fixture.seed.ID, &foreign.ID)
	ownErr := fixture.service.RevertToSnapshot(fixture.seed.ProjectID, fixture.seed.ID, &own.ID)

	assert.ErrorIs(t, foreignErr, app.ErrSnapshotNotLatest)
	assert.NoError(t, ownErr)
}
