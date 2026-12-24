package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L1917-L1927
func TestConnectionInfoFollowsTheCacheableExtraSpec(t *testing.T) {
	const typeID = "00000040-0000-4000-8000-000000000000"

	for _, test := range []struct {
		name, spec string
		want       bool
	}{
		{"exact text", "<is> True", true},
		{"other text", "true", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			now := time.Date(2026, time.December, 25, 9, 0, 0, 0, time.UTC)
			seed := domain.Volume{ID: fixtureID, ProjectID: "project", State: domain.StateAvailable, TypeID: typeID}
			service := newAttachActionService(t, seed, &now, typeID, managedAttachmentID)
			_, err := service.CreateVolumeType(app.VolumeTypeCreate{
				Name: "cached", Public: true,
				ExtraSpecs: map[string]domain.NullableText{"cacheable": {Value: test.spec, Valid: true}},
			})
			require.NoError(t, err)

			initialized, err := service.InitializeConnection(seed.ProjectID, seed.ID, nil)
			require.NoError(t, err)
			attached, err := service.CreateAttachment(seed.ProjectID, app.AttachmentCreateRequest{
				VolumeID: seed.ID, Connector: &app.AttachmentConnector{},
			})
			require.NoError(t, err)

			data, ok := initialized["data"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, test.want, data["cacheable"])
			assert.Equal(t, test.want, attached.ConnectionInfo["cacheable"])
		})
	}
}
