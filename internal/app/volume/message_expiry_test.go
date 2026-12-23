package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/manager.py#L129-L132
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L8412-L8421
func TestRecordingAMessageRemovesExpiredMessages(t *testing.T) {
	fixture := newBackupFixture(domain.Volume{ID: fixtureID, ProjectID: "project", Size: 1, State: domain.StateAvailable})
	service, seed := fixture.service, fixture.seed
	failExtension := func() {
		t.Helper()
		volume, err := service.Create(seed.ProjectID, seed.UserID, "", "", 1)
		require.NoError(t, err)
		require.NoError(t, service.CompleteCreation(volume.ID))
		require.NoError(t, service.StartExtension(seed.ProjectID, volume.ID, 2))
		require.NoError(t, service.FinishExtension(volume.ID, true))
	}
	messages := func() []app.MessageView {
		t.Helper()
		listed, err := service.Messages(app.MessageQuery{ProjectID: seed.ProjectID, Limit: 10})
		require.NoError(t, err)
		return listed
	}
	failExtension()
	first := messages()
	require.Len(t, first, 1)

	fixture.now = fixture.now.Add(30 * 24 * time.Hour)
	failExtension()
	atExpiry := messages()

	fixture.now = fixture.now.Add(time.Second)
	failExtension()
	expired := messages()

	assert.Len(t, atExpiry, 2)
	assert.Len(t, expired, 2)
	assert.NotContains(t, expired, first[0])
}
