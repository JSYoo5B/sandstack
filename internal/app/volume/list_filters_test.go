package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func newListFilterService(t *testing.T) (*app.Service, domain.Volume, *time.Time) {
	t.Helper()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seed := domain.Volume{
		ID: fixtureID, ProjectID: "owner", State: domain.StateAvailable, Size: 1,
		CreatedAt: now, UpdatedAt: now,
	}
	ids := []string{
		"20000000-0000-4000-8000-000000000000",
		"30000000-0000-4000-8000-000000000000",
		"40000000-0000-4000-8000-000000000000",
		"50000000-0000-4000-8000-000000000000",
	}
	service := app.New(seed, func() time.Time { return now }, func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	})
	return service, seed, &now
}

func listedVolumeIDs(t *testing.T, service *app.Service, filter app.ListFilter) []string {
	t.Helper()
	page, err := service.ListPage("owner", app.PageOptions{Filter: filter, Limit: -1, Sort: app.SortIDAscending})
	require.NoError(t, err)
	ids := []string{}
	for _, volume := range page.Volumes {
		ids = append(ids, volume.ID)
	}
	return ids
}

func TestVolumeListFiltersMatchSandStackColumns(t *testing.T) {
	service, seed, now := newListFilterService(t)
	*now = now.Add(time.Hour)
	created, err := service.Create(seed.ProjectID, "user", "second", "", 2)
	require.NoError(t, err)
	two, yes, no := 2, true, false
	boundary := seed.CreatedAt
	both := []string{seed.ID, created.ID}

	for name, test := range map[string]struct {
		filter app.ListFilter
		want   []string
	}{
		"unfiltered":            {app.ListFilter{}, both},
		"size":                  {app.ListFilter{Size: &two}, []string{created.ID}},
		"zone":                  {app.ListFilter{AvailabilityZone: &app.FieldMatch{Value: "nova"}}, both},
		"other zone":            {app.ListFilter{AvailabilityZone: &app.FieldMatch{Value: "other"}}, []string{}},
		"null zone":             {app.ListFilter{AvailabilityZone: &app.FieldMatch{Null: true}}, []string{}},
		"null migration status": {app.ListFilter{MigrationStatus: &app.FieldMatch{Null: true}}, both},
		"migration status":      {app.ListFilter{MigrationStatus: &app.FieldMatch{Value: "migrating"}}, []string{}},
		"null group":            {app.ListFilter{GroupID: &app.FieldMatch{Null: true}}, both},
		"group":                 {app.ListFilter{GroupID: &app.FieldMatch{Value: "group"}}, []string{}},
		"created after": {app.ListFilter{CreatedAt: app.TimeFilter{
			{Operator: app.TimeGreater, Time: boundary},
		}}, []string{created.ID}},
		"created either side": {app.ListFilter{CreatedAt: app.TimeFilter{
			{Operator: app.TimeLess, Time: boundary}, {Operator: app.TimeEqual, Time: boundary},
		}}, []string{seed.ID}},
		"updated not equal skips unset": {app.ListFilter{UpdatedAt: app.TimeFilter{
			{Operator: app.TimeNotEqual, Time: boundary.Add(time.Minute)},
		}}, []string{seed.ID}},
		"consumes quota":       {app.ListFilter{ConsumesQuota: &yes}, both},
		"does not consume":     {app.ListFilter{ConsumesQuota: &no}, []string{}},
		"unsatisfiable filter": {app.ListFilter{MatchNothing: true}, []string{}},
	} {
		got := listedVolumeIDs(t, service, test.filter)

		assert.Equal(t, test.want, got, name)
	}
}

func TestSnapshotAndBackupListsFilterSortByNameAndSkipOffset(t *testing.T) {
	service, seed, now := newListFilterService(t)
	var snapshots []domain.Snapshot
	for _, name := range []string{"b", "a"} {
		*now = now.Add(time.Minute)
		snapshot, err := service.CreateSnapshot(seed.ProjectID, seed.ID, app.SnapshotCreateOptions{
			Name: name, Metadata: map[string]string{"name": name},
		})
		require.NoError(t, err)
		require.NoError(t, service.FinishSnapshotCreation(snapshot.ID, false))
		snapshots = append(snapshots, snapshot)
	}
	var backups []domain.Backup
	for _, name := range []string{"b", "a"} {
		*now = now.Add(time.Minute)
		backup, err := service.CreateBackup(seed.ProjectID, seed.ID, app.BackupCreateOptions{Name: &name})
		require.NoError(t, err)
		require.NoError(t, service.FinishBackupCreation(backup.ID, false))
		backups = append(backups, backup)
	}
	zone, other, no := app.StandardAvailabilityZone, "other", false

	byName, byNameErr := service.ListSnapshotsPage(seed.ProjectID, app.SnapshotPageOptions{
		Sort: app.SortNameAscending, Limit: -1,
	})
	skipped, skippedErr := service.ListSnapshotsPage(seed.ProjectID, app.SnapshotPageOptions{
		Sort: app.SortNameDescending, Limit: -1, Offset: 1,
	})
	tagged, taggedErr := service.ListSnapshotsPage(seed.ProjectID, app.SnapshotPageOptions{
		Filter: app.SnapshotFilter{Metadata: map[string]string{"name": "b"}, AvailabilityZone: &zone}, Limit: -1,
	})
	unmatched, unmatchedErr := service.ListSnapshotsPage(seed.ProjectID, app.SnapshotPageOptions{
		Filter: app.SnapshotFilter{Metadata: map[string]string{}}, Limit: -1,
	})
	elsewhere, elsewhereErr := service.ListSnapshotsPage(seed.ProjectID, app.SnapshotPageOptions{
		Filter: app.SnapshotFilter{AvailabilityZone: &other}, Limit: -1,
	})
	quotaFree, quotaFreeErr := service.ListSnapshotsPage(seed.ProjectID, app.SnapshotPageOptions{
		Filter: app.SnapshotFilter{ConsumesQuota: &no}, Limit: -1,
	})
	backupsByName, backupsErr := service.ListBackupsPage(seed.ProjectID, app.BackupPageOptions{
		Sort: app.SortNameDescending, Limit: -1, Offset: 1,
	})

	require.NoError(t, byNameErr)
	assert.Equal(t, []string{snapshots[1].ID, snapshots[0].ID}, snapshotIDs(byName.Snapshots))
	require.NoError(t, skippedErr)
	assert.Equal(t, []string{snapshots[1].ID}, snapshotIDs(skipped.Snapshots))
	require.NoError(t, taggedErr)
	assert.Equal(t, []string{snapshots[0].ID}, snapshotIDs(tagged.Snapshots))
	require.NoError(t, unmatchedErr)
	assert.Empty(t, unmatched.Snapshots)
	require.NoError(t, elsewhereErr)
	assert.Empty(t, elsewhere.Snapshots)
	require.NoError(t, quotaFreeErr)
	assert.Empty(t, quotaFree.Snapshots)
	require.NoError(t, backupsErr)
	require.Len(t, backupsByName.Backups, 1)
	assert.Equal(t, backups[1].ID, backupsByName.Backups[0].ID)
}

func snapshotIDs(snapshots []domain.Snapshot) []string {
	ids := make([]string, len(snapshots))
	for i, snapshot := range snapshots {
		ids[i] = snapshot.ID
	}
	return ids
}
