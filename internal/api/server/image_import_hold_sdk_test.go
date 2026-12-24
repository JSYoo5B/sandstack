package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imageimport"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudObservesHeldImageImport(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewImageV2(authenticate(t, instance), gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	control := func(path string) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPut, imageControls+path, "",
			map[string]string{"X-SandStack-Admin-Token": adminToken})
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	importing := func() []images.Image {
		t.Helper()
		pages, err := images.List(client, images.ListOpts{Status: images.ImageStatusImporting}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := images.ExtractImages(pages)
		require.NoError(t, err)
		return listed
	}
	created, err := images.Create(ctx, client, images.CreateOpts{
		Name: "held import", DiskFormat: "raw", ContainerFormat: "bare",
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, imagedata.Stage(ctx, client, created.ID, strings.NewReader("payload")).ExtractErr())
	control("/hold-imports")

	result := imageimport.Create(ctx, client, created.ID, imageimport.CreateOpts{Name: imageimport.GlanceDirectMethod})
	require.NoError(t, result.ExtractErr())
	held, err := images.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, images.ImageStatusImporting, held.Status)
	assert.EqualValues(t, 7, held.SizeBytes)
	assert.NotEmpty(t, held.Properties["os_glance_import_task"])
	require.Len(t, importing(), 1)

	control("/images/" + created.ID + "/complete-import")
	active, err := images.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, images.ImageStatusActive, active.Status)
	assert.NotContains(t, active.Properties, "os_glance_import_task")
	assert.Empty(t, importing())
}
