package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/image/v2/images/requests.go#L45-L46
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/image/v2/images/requests.go#L293-L306
func TestGophercloudHidesGlanceImageFromDefaultList(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	ownerProvider := authenticate(t, instance)
	client, err := openstack.NewImageV2(ownerProvider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	consumer, err := openstack.NewImageV2(authenticateSecond(t, instance), gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	list := func(opts images.ListOpts) []string {
		t.Helper()
		pages, err := images.List(client, opts).AllPages(ctx)
		require.NoError(t, err)
		listed, err := images.ExtractImages(pages)
		require.NoError(t, err)
		ids := make([]string, len(listed))
		for i, image := range listed {
			ids[i] = image.ID
		}
		return ids
	}
	hidden, visibility := true, images.ImageVisibilityCommunity
	created, err := images.Create(ctx, client, images.CreateOpts{
		Name: "hidden SDK image", Visibility: &visibility, Hidden: &hidden,
	}).Extract()
	require.NoError(t, err)
	require.True(t, created.Hidden)

	read, readErr := images.Get(ctx, client, created.ID).Extract()
	consumerRead, consumerReadErr := images.Get(ctx, consumer, created.ID).Extract()
	defaultList := list(images.ListOpts{})
	hiddenList := list(images.ListOpts{Hidden: true})

	require.NoError(t, readErr)
	assert.True(t, read.Hidden)
	require.NoError(t, consumerReadErr)
	assert.True(t, consumerRead.Hidden)
	assert.Equal(t, []string{fixtureImageID}, defaultList)
	assert.Equal(t, []string{created.ID}, hiddenList)

	_, consumerErr := images.Update(ctx, consumer, created.ID, images.UpdateOpts{
		images.ReplaceImageHidden{NewHidden: false},
	}).Extract()
	_, propertyErr := images.Update(ctx, client, created.ID, images.UpdateOpts{
		images.UpdateImageProperty{Op: images.ReplaceOp, Name: "os_hidden", Value: "false"},
	}).Extract()
	shown, showErr := images.Update(ctx, client, created.ID, images.UpdateOpts{
		images.ReplaceImageHidden{NewHidden: false},
	}).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(consumerErr, http.StatusForbidden), "%v", consumerErr)
	assert.True(t, gophercloud.ResponseCodeIs(propertyErr, http.StatusBadRequest), "%v", propertyErr)
	require.NoError(t, showErr)
	assert.False(t, shown.Hidden)
	assert.Equal(t, []string{created.ID, fixtureImageID}, list(images.ListOpts{}))
	assert.Empty(t, list(images.ListOpts{Hidden: true}))
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L528-L534
func TestGlanceHiddenImageListWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	status, _, body := request(t, instance, http.MethodPost, imagesPath, `{"name":"wire-hidden","os_hidden":true}`, auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		ID     string          `json:"id"`
		Hidden json.RawMessage `json:"os_hidden"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	require.Equal(t, "true", string(created.Hidden))
	listIDs := func(t *testing.T, query string) []string {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, imagesPath+query, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page struct {
			Images []struct {
				ID     string          `json:"id"`
				Hidden json.RawMessage `json:"os_hidden"`
			} `json:"images"`
			First string `json:"first"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		ids := make([]string, len(page.Images))
		for i, image := range page.Images {
			ids[i] = image.ID + "=" + string(image.Hidden)
		}
		return ids
	}

	defaultList := listIDs(t, "")
	hiddenList := listIDs(t, "?os_hidden=true")
	upperHiddenList := listIDs(t, "?os_hidden=TRUE")
	visibleList := listIDs(t, "?os_hidden=false")
	status, _, detail := request(t, instance, http.MethodGet, imagesPath+"/"+created.ID, "", auth)

	assert.Equal(t, []string{fixtureImageID + "=false"}, defaultList)
	assert.Equal(t, []string{created.ID + "=true"}, hiddenList)
	assert.Equal(t, hiddenList, upperHiddenList)
	assert.Equal(t, defaultList, visibleList)
	assert.Equal(t, http.StatusOK, status, "%s", detail)

	for query, message := range map[string]string{
		"?os_hidden=yes": "Invalid value 'yes' for 'os_hidden' filter. Valid values are 'true' or 'false'.",
		"?os_hidden=":    "Invalid value '' for 'os_hidden' filter. Valid values are 'true' or 'false'.",
		"?os_hidden=1":   "Invalid value '1' for 'os_hidden' filter. Valid values are 'true' or 'false'.",
	} {
		t.Run(query, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodGet, imagesPath+query, "", auth)

			assert.Equal(t, http.StatusBadRequest, status)
			assert.Equal(t, message, glanceErrorMessage(t, body))
		})
	}

	for _, invalid := range []string{`null`, `"true"`, `1`} {
		t.Run(invalid, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodPost, imagesPath,
				`{"name":"invalid-hidden","os_hidden":`+invalid+`}`, auth)

			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		})
	}
}
