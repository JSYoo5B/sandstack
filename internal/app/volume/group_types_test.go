package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const absentGroupTypeID = "0b6ad7e4-3a87-4c9f-9a1e-6f3c2d1b5e70"

func TestCreateGroupFollowsCinderLookupOrder(t *testing.T) {
	service := app.New(domain.Volume{ID: fixtureID, ProjectID: "project"}, time.Now, nil)
	reservedID := service.DefaultCGSnapshotGroupTypeID()

	for _, test := range []struct {
		name        string
		groupType   string
		volumeTypes []string
		want        error
	}{
		{"missing volume type name", absentGroupTypeID, []string{"standard", "missing"},
			app.VolumeTypeNotFoundError{Selector: "missing", ByName: true}},
		{"missing volume type ID", reservedID, []string{absentGroupTypeID},
			app.VolumeTypeNotFoundError{Selector: absentGroupTypeID}},
		{"missing group type ID", absentGroupTypeID, []string{"standard", cinderDefaultTypeID},
			app.GroupTypeNotFoundError{Selector: absentGroupTypeID}},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := service.CreateGroup(app.NewGroup{GroupTypeID: test.groupType, VolumeTypes: test.volumeTypes})

			assert.Equal(t, test.want, err)
		})
	}
}

func TestCreateVolumeInAGroupLooksUpSourcesFirst(t *testing.T) {
	service := app.New(domain.Volume{ID: fixtureID, ProjectID: "project"}, time.Now, nil)
	groupID := absentGroupTypeID
	before := service.List("project", app.ListFilter{})

	_, typeErr := service.CreateVolume("project", "user", app.CreateRequest{VolumeType: "missing", GroupID: &groupID})
	_, snapshotErr := service.CreateVolume("project", "user", app.CreateRequest{SnapshotID: "missing", GroupID: &groupID})
	_, sourceErr := service.CreateVolume("project", "user", app.CreateRequest{SourceVolumeID: "missing", GroupID: &groupID})
	_, groupErr := service.CreateVolume("project", "user", app.CreateRequest{
		Size: 1, SourceVolumeID: fixtureID, GroupID: &groupID,
	})

	assert.ErrorIs(t, typeErr, app.ErrVolumeTypeNotFound)
	assert.ErrorIs(t, snapshotErr, app.ErrSnapshotNotFound)
	assert.ErrorIs(t, sourceErr, app.ErrVolumeSourceNotFound)
	assert.ErrorIs(t, groupErr, app.ErrGroupNotFound)
	assert.Equal(t, before, service.List("project", app.ListFilter{}))
}
