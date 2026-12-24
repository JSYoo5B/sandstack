package server_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imageimport"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudImageChecksumIsReadOnly(t *testing.T) {
	instance := startServer(t, "")
	client := imageClients(t, authenticate(t, instance))[0]
	before, err := images.Get(t.Context(), client, fixtureImageID).Extract()
	require.NoError(t, err)

	_, err = images.Update(t.Context(), client, fixtureImageID, images.UpdateOpts{
		images.ReplaceImageChecksum{Checksum: "00000000000000000000000000000000"},
	}).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	assert.ErrorContains(t, err, "Attribute 'checksum' is read-only.")
	after, err := images.Get(t.Context(), client, fixtureImageID).Extract()
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

func TestGophercloudWebDownloadImportIsRefused(t *testing.T) {
	instance := startServer(t, "")
	client := imageClients(t, authenticate(t, instance))[0]
	created, err := images.Create(t.Context(), client, images.CreateOpts{
		Name: "no web download", DiskFormat: "raw", ContainerFormat: "bare",
	}).Extract()
	require.NoError(t, err)

	err = imageimport.Create(t.Context(), client, created.ID, imageimport.CreateOpts{
		Name: imageimport.WebDownloadMethod, URI: "http://example.invalid/image.raw",
	}).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	assert.ErrorContains(t, err, "Unknown import method name 'web-download'.")
	current, err := images.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, images.ImageStatusQueued, current.Status)
}

func TestGophercloudImageDateFilters(t *testing.T) {
	instance := startServer(t, "")
	client := imageClients(t, authenticate(t, instance))[0]
	created, err := images.Create(t.Context(), client, images.CreateOpts{Name: "dated"}).Extract()
	require.NoError(t, err)
	past, future := created.CreatedAt.Add(-time.Hour), created.CreatedAt.Add(time.Hour)

	for _, tc := range []struct {
		filter       images.ImageDateFilter
		past, future bool
	}{
		{"", false, false},
		{images.FilterEQ, false, false},
		{images.FilterNEQ, true, true},
		{images.FilterGT, true, false},
		{images.FilterGTE, true, false},
		{images.FilterLT, false, true},
		{images.FilterLTE, false, true},
	} {
		for date, listed := range map[time.Time]bool{past: tc.past, future: tc.future} {
			query := &images.ImageDateQuery{Date: date, Filter: tc.filter}
			want := []string{}
			if listed {
				want = append(want, created.ID)
			}

			assert.Equal(t, want, listedImageIDs(t, client, images.ListOpts{Name: "dated", CreatedAtQuery: query}),
				"created_at %s %s", tc.filter, date)
			assert.Equal(t, want, listedImageIDs(t, client, images.ListOpts{Name: "dated", UpdatedAtQuery: query}),
				"updated_at %s %s", tc.filter, date)
		}
	}
}
