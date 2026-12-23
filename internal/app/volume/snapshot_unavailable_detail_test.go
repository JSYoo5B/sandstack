package volume_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func snapshotDetailFixture(t *testing.T) (*app.Service, domain.Volume, domain.Snapshot) {
	t.Helper()
	seed := domain.Volume{ID: fixtureID, ProjectID: "owner", UserID: "user", Size: 1}
	id := 0
	service := app.New(seed, func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) }, func() string {
		id++
		return fmt.Sprintf("%08x-0000-4000-8000-000000000000", id)
	})
	snapshot, err := service.CreateSnapshot(seed.ProjectID, seed.ID, app.SnapshotCreateOptions{
		Metadata: map[string]string{"purpose": "backup"},
	})
	require.NoError(t, err)
	return service, seed, snapshot
}

// The snapshot show path has no status gate; a creating snapshot is readable.
// https://github.com/openstack/cinder/blob/60299d2ecc26cf864bb13a51f10cf3944fd549a0/cinder/api/v3/snapshots.py#L57-L65
func TestConcurrentSnapshotDetailReadsConsumeOneFailure(t *testing.T) {
	service, seed, baseline := snapshotDetailFixture(t)
	require.NoError(t, service.SetSnapshotUnavailableDetail(baseline.ID, true))
	require.NoError(t, service.SetSnapshotUnavailableDetail(baseline.ID, true))

	const attempts = 16
	type result struct {
		snapshot domain.Snapshot
		err      error
	}
	start := make(chan struct{})
	results := make(chan result, attempts)
	for range attempts {
		go func() {
			<-start
			snapshot, err := service.GetSnapshotDetail(seed.ProjectID, baseline.ID)
			results <- result{snapshot: snapshot, err: err}
		}()
	}
	close(start)
	failures := 0
	for range attempts {
		response := <-results
		if errors.Is(response.err, app.ErrSnapshotDetailUnavailable) {
			failures++
			assert.Empty(t, response.snapshot)
			continue
		}
		assert.NoError(t, response.err)
		assert.Equal(t, baseline, response.snapshot)
	}
	assert.Equal(t, 1, failures)
}

func TestSnapshotDetailFailureDoesNotAffectMetadataMutationsOrCloning(t *testing.T) {
	service, seed, snapshot := snapshotDetailFixture(t)
	require.NoError(t, service.SetSnapshotUnavailableDetail(snapshot.ID, true))
	_, foreignErr := service.GetSnapshotDetail("foreign", snapshot.ID)
	assert.ErrorIs(t, foreignErr, app.ErrSnapshotNotFound)
	_, missingErr := service.GetSnapshotDetail(seed.ProjectID, "missing")
	assert.ErrorIs(t, missingErr, app.ErrSnapshotNotFound)
	assert.Equal(t, []domain.Snapshot{snapshot}, service.ListSnapshots(seed.ProjectID))
	page, err := service.ListSnapshotsPage(seed.ProjectID, app.SnapshotPageOptions{Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Snapshot{snapshot}, page.Snapshots)
	read, err := service.GetSnapshot(seed.ProjectID, snapshot.ID)
	require.NoError(t, err)
	assert.Equal(t, snapshot.Metadata, read.Metadata)
	_, err = service.MergeSnapshotMetadata(seed.ProjectID, snapshot.ID, map[string]string{"stage": "ready"})
	require.NoError(t, err)
	name := domain.NullableText{Value: "renamed", Valid: true}
	_, _, err = service.UpdateSnapshot(seed.ProjectID, snapshot.ID, app.TextUpdate{Name: &name})
	require.NoError(t, err)
	require.NoError(t, service.FinishSnapshotCreation(snapshot.ID, false))
	created, err := service.CreateFromSnapshot(seed.ProjectID, seed.UserID, snapshot.ID, "clone", "", 0)
	require.NoError(t, err)
	require.NoError(t, service.CompleteCreation(created.ID))
	_, err = service.CreateServerSnapshot(seed.ProjectID, false, seed.UserID, seed.ID, "nova snapshot")
	require.NoError(t, err)
	current, err := service.GetSnapshot(seed.ProjectID, snapshot.ID)
	require.NoError(t, err)

	_, failure := service.GetSnapshotDetail(seed.ProjectID, snapshot.ID)
	assert.ErrorIs(t, failure, app.ErrSnapshotDetailUnavailable)
	recovered, err := service.GetSnapshotDetail(seed.ProjectID, snapshot.ID)
	require.NoError(t, err)
	assert.Equal(t, current, recovered)
	recovered.Metadata["stage"] = "caller mutation"
	again, err := service.GetSnapshotDetail(seed.ProjectID, snapshot.ID)
	require.NoError(t, err)
	assert.Equal(t, current, again)
}

func TestSnapshotDetailFailureCancellationDeleteReuseAndReset(t *testing.T) {
	service, seed, snapshot := snapshotDetailFixture(t)
	require.NoError(t, service.SetSnapshotUnavailableDetail(snapshot.ID, true))
	require.NoError(t, service.SetSnapshotUnavailableDetail(snapshot.ID, false))
	require.NoError(t, service.SetSnapshotUnavailableDetail(snapshot.ID, false))
	_, err := service.GetSnapshotDetail(seed.ProjectID, snapshot.ID)
	require.NoError(t, err)
	require.NoError(t, service.SetSnapshotUnavailableDetail(snapshot.ID, true))
	_, err = service.GetSnapshotDetail(seed.ProjectID, snapshot.ID)
	assert.ErrorIs(t, err, app.ErrSnapshotDetailUnavailable)
	require.NoError(t, service.FinishSnapshotCreation(snapshot.ID, true))
	require.NoError(t, service.SetSnapshotUnavailableDetail(snapshot.ID, true))
	require.NoError(t, service.DeleteSnapshot(seed.ProjectID, snapshot.ID))
	assert.ErrorIs(t, service.SetSnapshotUnavailableDetail(snapshot.ID, true), app.ErrSnapshotNotFound)
	assert.ErrorIs(t, service.SetSnapshotUnavailableDetail(snapshot.ID, false), app.ErrSnapshotNotFound)

	service = app.New(seed, time.Now, func() string { return snapshot.ID })
	replacement, err := service.CreateSnapshot(seed.ProjectID, seed.ID, app.SnapshotCreateOptions{})
	require.NoError(t, err)
	require.NoError(t, service.FinishSnapshotCreation(replacement.ID, false))
	require.NoError(t, service.SetSnapshotUnavailableDetail(replacement.ID, true))
	require.NoError(t, service.DeleteSnapshot(seed.ProjectID, replacement.ID))
	reused, err := service.CreateSnapshot(seed.ProjectID, seed.ID, app.SnapshotCreateOptions{Name: "reused"})
	require.NoError(t, err)
	require.Equal(t, replacement.ID, reused.ID)
	got, err := service.GetSnapshotDetail(seed.ProjectID, reused.ID)
	require.NoError(t, err)
	assert.Equal(t, reused, got)
	require.NoError(t, service.SetSnapshotUnavailableDetail(reused.ID, true))
	service.Reset()
	_, err = service.GetSnapshotDetail(seed.ProjectID, replacement.ID)
	assert.ErrorIs(t, err, app.ErrSnapshotNotFound)
	assert.ErrorIs(t, service.SetSnapshotUnavailableDetail(replacement.ID, false), app.ErrSnapshotNotFound)
	restored, err := service.CreateSnapshot(seed.ProjectID, seed.ID, app.SnapshotCreateOptions{Name: "after reset"})
	require.NoError(t, err)
	require.Equal(t, reused.ID, restored.ID)
	got, err = service.GetSnapshotDetail(seed.ProjectID, restored.ID)
	require.NoError(t, err)
	assert.Equal(t, restored, got)
}

func TestSnapshotDetailFailureFollowsTransferredOwnership(t *testing.T) {
	service, seed, snapshot := snapshotDetailFixture(t)
	service.WithTransferKeys(func() string { return "proof" })
	require.NoError(t, service.FinishSnapshotCreation(snapshot.ID, false))
	require.NoError(t, service.SetSnapshotUnavailableDetail(snapshot.ID, true))
	transfer, err := service.CreateTransfer(seed.ProjectID, seed.ID, nil, false, false)
	require.NoError(t, err)
	_, err = service.AcceptTransfer("receiver", "receiver-user", transfer.Transfer.ID, transfer.AuthKey, false)
	require.NoError(t, err)

	_, donorErr := service.GetSnapshotDetail(seed.ProjectID, snapshot.ID)
	assert.ErrorIs(t, donorErr, app.ErrSnapshotNotFound)
	_, receiverErr := service.GetSnapshotDetail("receiver", snapshot.ID)
	assert.ErrorIs(t, receiverErr, app.ErrSnapshotDetailUnavailable)
	recovered, err := service.GetSnapshotDetail("receiver", snapshot.ID)
	require.NoError(t, err)
	assert.Equal(t, "receiver", recovered.ProjectID)
}
