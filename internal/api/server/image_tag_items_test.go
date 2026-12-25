package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudAddsAndRemovesSingleImageTags(t *testing.T) {
	instance := startServer(t, "")
	ownFixtureImage(t, instance)
	provider := authenticate(t, instance)
	client, err := openstack.NewImageV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	tagURL := func(tag string) string {
		return client.ServiceURL("images", fixtureImageID, "tags", url.PathEscape(tag))
	}
	noContent := &gophercloud.RequestOpts{OkCodes: []int{http.StatusNoContent}}
	const spaced = "blue + lab"
	baseline, err := images.Get(ctx, client, fixtureImageID).Extract()
	require.NoError(t, err)
	require.Empty(t, baseline.Tags)

	_, err = client.Put(ctx, tagURL(spaced), nil, nil, noContent)
	require.NoError(t, err)
	_, err = client.Put(ctx, tagURL("plain"), nil, nil, noContent)
	require.NoError(t, err)
	_, err = client.Put(ctx, tagURL(spaced), nil, nil, noContent)
	require.NoError(t, err)
	tagged, err := images.Get(ctx, client, fixtureImageID).Extract()
	require.NoError(t, err)

	assert.ElementsMatch(t, []string{spaced, "plain"}, tagged.Tags)
	assert.False(t, tagged.UpdatedAt.Before(baseline.UpdatedAt))

	_, err = client.Delete(ctx, tagURL(spaced), noContent)
	require.NoError(t, err)
	_, missingErr := client.Delete(ctx, tagURL(spaced), noContent)
	removed, err := images.Get(ctx, client, fixtureImageID).Extract()
	require.NoError(t, err)

	assert.Equal(t, []string{"plain"}, removed.Tags)
	assert.True(t, gophercloud.ResponseCodeIs(missingErr, http.StatusNotFound), "missing tag: %v", missingErr)
}

func TestImageTagItemWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance)
	other := authenticateSecond(t, instance)
	auth := map[string]string{"X-Auth-Token": owner.Token()}
	otherAuth := map[string]string{"X-Auth-Token": other.Token()}
	create := func(visibility string) string {
		t.Helper()
		status, _, data := request(t, instance, http.MethodPost, imagesPath,
			`{"name":"tagged","visibility":"`+visibility+`"}`, auth)
		require.Equal(t, http.StatusCreated, status, "%s", data)
		var image struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(data, &image))
		return image.ID
	}
	type imageState struct {
		Tags      []string `json:"tags"`
		UpdatedAt string   `json:"updated_at"`
	}
	read := func(id string) imageState {
		t.Helper()
		status, _, data := request(t, instance, http.MethodGet, imagesPath+"/"+id, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", data)
		var image imageState
		require.NoError(t, json.Unmarshal(data, &image))
		return image
	}
	tagPath := func(id, tag string) string {
		return imagesPath + "/" + id + "/tags/" + url.PathEscape(tag)
	}
	community := create("community")
	private := create("private")
	const missing = "00000000-0000-4000-8000-000000000000"

	status, _, body := request(t, instance, http.MethodPut, tagPath(community, "kept"), "", auth)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	status, _, body = request(t, instance, http.MethodPut, tagPath(community, "kept"), "", auth)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	before := read(community)
	require.Equal(t, []string{"kept"}, before.Tags)

	// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_tags.py#L46-L112
	for _, test := range []struct {
		name    string
		method  string
		path    string
		headers map[string]string
		status  int
		message string
	}{
		{"add to unknown image", http.MethodPut, tagPath(missing, "new"), auth,
			http.StatusNotFound, "Image " + missing + " not found."},
		{"remove from unknown image", http.MethodDelete, tagPath(missing, "kept"), auth,
			http.StatusNotFound, "Image " + missing + " not found."},
		{"add to hidden image", http.MethodPut, tagPath(private, "new"), otherAuth,
			http.StatusNotFound, "Image " + private + " not found."},
		{"remove from hidden image", http.MethodDelete, tagPath(private, "kept"), otherAuth,
			http.StatusNotFound, "Image " + private + " not found."},
		{"add to visible image", http.MethodPut, tagPath(community, "new"), otherAuth,
			http.StatusForbidden, "You are not authorized to complete modify_image action."},
		{"remove from visible image", http.MethodDelete, tagPath(community, "kept"), otherAuth,
			http.StatusForbidden, "You are not authorized to complete modify_image action."},
		{"remove absent tag", http.MethodDelete, tagPath(community, "absent"), auth,
			http.StatusNotFound, "The resource could not be found."},
		{"add too long tag", http.MethodPut, tagPath(missing, strings.Repeat("a", 256)), auth,
			http.StatusBadRequest, "Provided object does not match schema 'image': '" + strings.Repeat("a", 256) +
				"' is too long\n\n" +
				"Failed validating 'maxLength' in schema['properties']['tags']['items']:\n" +
				"    {'type': 'string', 'maxLength': 255}\n\n" +
				"On instance['tags'][0]:\n" +
				"    '" + strings.Repeat("a", 256) + "'"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := request(t, instance, test.method, test.path, "", test.headers)

			assert.Equal(t, test.status, status, "%s", body)
			assert.Equal(t, strings.ReplaceAll(test.message, "\n", " "), glanceErrorMessage(t, body))
		})
	}
	assert.Equal(t, before, read(community))

	limitTag := strings.Repeat("단어 ", 85)
	longTag := limitTag + "끝"
	status, _, body = request(t, instance, http.MethodPut, tagPath(community, limitTag), "", auth)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPut, tagPath(community, longTag), "", auth)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.Equal(t, strings.ReplaceAll("Provided object does not match schema 'image': '"+longTag+"' is too long\n\n"+
		"Failed validating 'maxLength' in schema['properties']['tags']['items']:\n"+
		"    {'type': 'string', 'maxLength': 255}\n\n"+
		"On instance['tags'][0]:\n"+
		"    ('"+strings.Repeat("단어 ", 23)+"'\n"+
		"     '"+strings.Repeat("단어 ", 23)+"'\n"+
		"     '"+strings.Repeat("단어 ", 23)+"'\n"+
		"     '"+strings.Repeat("단어 ", 16)+"끝')", "\n", " "), glanceErrorMessage(t, body))

	for i := 2; i < 128; i++ {
		status, _, body = request(t, instance, http.MethodPut, tagPath(community, fmt.Sprintf("tag-%03d", i)), "", auth)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	full := read(community)
	require.Len(t, full.Tags, 128)
	status, _, body = request(t, instance, http.MethodPut, tagPath(community, "kept"), "", auth)
	assert.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPut, tagPath(community, "one-more"), "", auth)
	assert.Equal(t, http.StatusRequestEntityTooLarge, status, "%s", body)
	assert.Equal(t, "Image tag limit exceeded for image "+community+": The limit has been exceeded on the "+
		"number of allowed image tags. Attempted: 129, Maximum: 128:", glanceErrorMessage(t, body))
	assert.ElementsMatch(t, full.Tags, read(community).Tags)

	status, _, body = request(t, instance, http.MethodDelete, tagPath(community, "kept"), "", auth)
	assert.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	assert.NotContains(t, read(community).Tags, "kept")
}
