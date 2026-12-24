package image_test

import (
	"fmt"
	"maps"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

func TestImagePropertyChangesPreserveSnapshotsAndPendingDetailFailures(t *testing.T) {
	initial := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, state := range []string{"queued", "active", "uploading", "deactivated"} {
		t.Run(state, func(t *testing.T) {
			now := initial.Add(time.Hour)
			seed := domain.Image{
				ID: "image", ProjectID: "owner", Visibility: domain.VisibilityPrivate, UpdatedAt: initial,
				Queued: state == "queued", Staged: state == "uploading", Deactivated: state == "deactivated",
			}
			service := app.New(seed, func() time.Time { return now }, "", nil)
			require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
			change := app.PropertyChange{Operation: app.PropertyAdd, Name: "role", Value: "web"}
			added, err := service.Update(asMember(seed.ProjectID), seed.ID, app.ImageUpdate{Property: &change})
			require.NoError(t, err)
			assert.Equal(t, map[string]string{"role": "web"}, added.Properties)
			assert.Equal(t, now, added.UpdatedAt)
			now = now.Add(time.Hour)
			unchanged, err := service.Update(asMember(seed.ProjectID), seed.ID, app.ImageUpdate{Property: &change})
			require.NoError(t, err)
			assert.Equal(t, now, unchanged.UpdatedAt)
			unchanged.UpdatedAt = added.UpdatedAt
			assert.Equal(t, added, unchanged)
			change.Value = "worker"
			overwritten, err := service.Update(asMember(seed.ProjectID), seed.ID, app.ImageUpdate{Property: &change})
			require.NoError(t, err)
			assert.Equal(t, "worker", overwritten.Properties["role"])
			assert.Equal(t, "web", added.Properties["role"])
			added.Properties["role"] = "caller mutation"
			current, err := service.Get(seed.ProjectID, seed.ID)
			require.NoError(t, err)
			assert.Equal(t, overwritten, current)
			change.Operation, change.Value = app.PropertyReplace, ""
			replaced, err := service.Update(asMember(seed.ProjectID), seed.ID, app.ImageUpdate{Property: &change})
			require.NoError(t, err)
			assert.Equal(t, map[string]string{"role": ""}, replaced.Properties)
			change.Operation = app.PropertyRemove
			removed, err := service.Update(asMember(seed.ProjectID), seed.ID, app.ImageUpdate{Property: &change})
			require.NoError(t, err)
			assert.Empty(t, removed.Properties)
			_, err = service.GetDetail(asMember(seed.ProjectID), seed.ID)
			assert.ErrorIs(t, err, app.ErrDetailUnavailable)
			for _, operation := range []app.PropertyOperation{app.PropertyReplace, app.PropertyRemove} {
				change.Operation = operation
				name := "must not commit"
				_, err := service.Update(asMember(seed.ProjectID), seed.ID, app.ImageUpdate{Name: &name, Property: &change})
				var missing *app.PropertyNotFoundError
				require.ErrorAs(t, err, &missing)
				assert.Equal(t, "role", missing.Name)
				assert.EqualError(t, err, "Property role does not exist.")
				current, err := service.Get(seed.ProjectID, seed.ID)
				require.NoError(t, err)
				assert.Equal(t, removed, current)
			}
		})
	}
}

// Quota enforcement is triggered by a new property key, not an overwrite.
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/quota/__init__.py#L101-L120
func TestImagePropertyQuotaCountsStoredKeysAndRemovalFreesSpace(t *testing.T) {
	properties := map[string]string{"os_glance_internal": "service", "os_glancex": "also excluded"}
	for i := range app.MaxImageProperties {
		properties[fmt.Sprintf("existing_%03d", i)] = "seeded"
	}
	seed := domain.Image{ID: "image", ProjectID: "owner", Visibility: domain.VisibilityPrivate, Properties: properties}
	service := app.New(seed, time.Now, "", nil)
	baseline, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	change := app.PropertyChange{Operation: app.PropertyAdd, Name: "new_key", Value: "value"}
	name := "must not commit"
	_, err = service.Update(asMember(seed.ProjectID), seed.ID, app.ImageUpdate{Name: &name, Property: &change})
	var quota *app.PropertyQuotaError
	require.ErrorAs(t, err, &quota)
	assert.Equal(t, 129, quota.Attempted)
	assert.Equal(t, 128, quota.Maximum)
	assert.EqualError(t, err,
		"The limit has been exceeded on the number of allowed image properties. Attempted: 129, Maximum: 128")
	current, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, baseline, current)
	_, err = service.Update(asMember("foreign"), seed.ID, app.ImageUpdate{Property: &change})
	assert.ErrorIs(t, err, app.ErrImageNotFound)
	change.Name = "existing_000"
	updated, err := service.Update(asMember(seed.ProjectID), seed.ID, app.ImageUpdate{Property: &change})
	require.NoError(t, err)
	assert.Equal(t, "value", updated.Properties[change.Name])
	assert.Equal(t, "seeded", properties[change.Name])
	change.Operation = app.PropertyRemove
	_, err = service.Update(asMember(seed.ProjectID), seed.ID, app.ImageUpdate{Property: &change})
	require.NoError(t, err)
	change.Operation, change.Name = app.PropertyAdd, "new_key"
	final, err := service.Update(asMember(seed.ProjectID), seed.ID, app.ImageUpdate{Property: &change})
	require.NoError(t, err)
	assert.Len(t, final.Properties, app.MaxImageProperties+2)
	assert.Equal(t, "value", final.Properties["new_key"])
	assert.False(t, maps.Equal(baseline.Properties, final.Properties))
	assert.Equal(t, baseline.Properties, properties)
}
