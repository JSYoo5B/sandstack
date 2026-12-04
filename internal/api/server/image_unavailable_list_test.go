package server_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These project-scoped failure URLs are SandStack controls, covered by the
// deterministic scenario and real-client verification policies in ADRs 0008/0009.
func TestGophercloudRetriesFilteredImagePagesAfterOneProjectListFailure(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	clients, ctx := imageClients(t, provider, second), t.Context()
	owner, consumer := clients[0], clients[1]
	private := images.ImageVisibilityPrivate
	created := make([]images.Image, 0, 2)
	for range 2 {
		image, err := images.Create(ctx, owner, images.CreateOpts{
			Name: "list retry", Visibility: &private, ContainerFormat: "bare", DiskFormat: "qcow2",
		}).Extract()
		require.NoError(t, err)
		tagged, err := images.Update(ctx, owner, image.ID, images.UpdateOpts{
			images.ReplaceImageTags{NewTags: []string{"list%2F+", "same filter"}},
		}).Extract()
		require.NoError(t, err)
		created = append(created, *tagged)
	}
	opts := images.ListOpts{
		Owner: created[0].Owner, Name: "list retry", Status: images.ImageStatusQueued,
		ContainerFormat: "bare", DiskFormat: "qcow2", Tags: created[0].Tags, Limit: 1,
	}
	pages, err := images.List(owner, opts).AllPages(ctx)
	require.NoError(t, err)
	baseline, err := images.ExtractImages(pages)
	require.NoError(t, err)
	assert.ElementsMatch(t, created, baseline)
	control := "/_sandstack/image/projects/" + created[0].Owner + "/unavailable-list"
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	for range 2 {
		status, _, body := request(t, instance, http.MethodPut, control, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Empty(t, body)
	}
	metadata, err := images.Get(ctx, owner, created[0].ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &created[0], metadata)
	pages, err = images.List(consumer, opts).AllPages(ctx)
	require.NoError(t, err)
	foreign, err := images.ExtractImages(pages)
	require.NoError(t, err)
	assert.Empty(t, foreign, "the owner filter does not select which requester's failure is consumed")

	_, err = images.List(owner, opts).AllPages(ctx)

	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	// Retry explicitly with a fresh pager and identical options.
	pages, err = images.List(owner, opts).AllPages(ctx)
	require.NoError(t, err)
	recovered, err := images.ExtractImages(pages)
	require.NoError(t, err)
	assert.Equal(t, baseline, recovered)
	pages, err = images.List(owner, opts).AllPages(ctx)
	require.NoError(t, err)
	repeated, err := images.ExtractImages(pages)
	require.NoError(t, err)
	assert.Equal(t, baseline, repeated, "two arms preserve one pending failure")
	metadata, err = images.Get(ctx, owner, created[0].ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &created[0], metadata)
}

func TestImageListFailureControlsRespectValidationCancellationAndReset(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	clients, ctx := imageClients(t, provider, second), t.Context()
	primaryID, secondaryID := tokenProjectID(t, provider), tokenProjectID(t, second)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	encodedID := fmt.Sprintf("%%%02X%s", secondaryID[0], secondaryID[1:])
	encoded := "/_sandstack/image/projects/" + encodedID + "/unavailable-list"
	doubled := "/_sandstack/image/projects/" + fmt.Sprintf("%%25%02X%s", secondaryID[0], secondaryID[1:]) + "/unavailable-list"
	primaryControl := "/_sandstack/image/projects/" + primaryID + "/unavailable-list"
	secondaryAuth := map[string]string{"X-Auth-Token": second.Token()}
	control := func(method, path string) {
		t.Helper()
		status, _, body := request(t, instance, method, path, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Empty(t, body)
	}
	assertEmptyList := func(path string) {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, path, "", secondaryAuth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page struct {
			Images []images.Image `json:"images"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Images)
		assert.Empty(t, page.Images)
	}
	assertUnavailable := func(path string) {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, path, "", secondaryAuth)
		require.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
		assert.Equal(t, "no-store", headers.Get("Cache-Control"))
		assert.Equal(t, glancePlainErrorType, headers.Get("Content-Type"))
		assert.Empty(t, headers.Get("Retry-After"))
		assert.Empty(t, headers.Get("WWW-Authenticate"))
		assert.Equal(t, "Image list is temporarily unavailable.", glanceErrorMessage(t, body))
	}
	unauthorized := func(method, mode string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, instance.URL+encoded, nil)
		require.NoError(t, err)
		switch mode {
		case "wrong":
			req.Header.Set("X-SandStack-Admin-Token", provider.Token())
		case "duplicate":
			req.Header.Add("X-SandStack-Admin-Token", adminToken)
			req.Header.Add("X-SandStack-Admin-Token", adminToken)
		}
		response, err := instance.Client().Do(req)
		require.NoError(t, err)
		body, readErr := io.ReadAll(response.Body)
		closeErr := response.Body.Close()
		require.NoError(t, readErr)
		require.NoError(t, closeErr)
		require.Equal(t, http.StatusUnauthorized, response.StatusCode, "%s", body)
	}
	for _, mode := range []string{"missing", "wrong", "duplicate"} {
		unauthorized(http.MethodPut, mode)
	}
	assertEmptyList(imagesPath)
	// The created secondary project is known even though it owns no images.
	for range 2 {
		control(http.MethodPut, encoded)
	}
	for _, mode := range []string{"missing", "wrong", "duplicate"} {
		unauthorized(http.MethodDelete, mode)
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		for _, path := range []string{doubled, "/_sandstack/image/projects/not-a-project/unavailable-list"} {
			status, _, body := request(t, instance, method, path, "", admin)
			require.Equal(t, http.StatusNotFound, status, "%s", body)
			assert.Equal(t, "Project not found\n", string(body))
		}
	}
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	for _, test := range []struct {
		path, token string
		status      int
	}{
		{imagesPath, "", http.StatusUnauthorized},
		{imagesPath, "invalid-token", http.StatusUnauthorized},
		{imagesPath, unscoped.Token(), http.StatusForbidden},
		{imagesPath + "?name=%zz", second.Token(), http.StatusBadRequest},
		{imagesPath + "?protected=maybe", second.Token(), http.StatusBadRequest},
		{imagesPath + "?marker=" + missingNetworkMarker, second.Token(), http.StatusBadRequest},
		{imagesPath + "?marker=" + fixtureImageID, second.Token(), http.StatusForbidden},
	} {
		status, _, body := request(t, instance, http.MethodGet, test.path, "", map[string]string{"X-Auth-Token": test.token})
		require.Equal(t, test.status, status, "%s", body)
	}
	metadata, err := images.Get(ctx, clients[0], fixtureImageID).Extract()
	require.NoError(t, err)
	pages, err := images.List(clients[0], images.ListOpts{}).AllPages(ctx)
	require.NoError(t, err)
	primaryImages, err := images.ExtractImages(pages)
	require.NoError(t, err)
	assert.Equal(t, []images.Image{*metadata}, primaryImages)
	assertUnavailable(imagesPath + "?limit=0&owner=absent")
	assertEmptyList(imagesPath + "?limit=0&owner=absent")
	control(http.MethodPut, encoded)
	assertUnavailable(imagesPath + "?owner=" + primaryID)
	assertEmptyList(imagesPath + "?owner=" + primaryID)
	control(http.MethodPut, encoded)
	for range 2 {
		control(http.MethodDelete, encoded)
	}
	assertEmptyList(imagesPath)
	control(http.MethodPut, primaryControl)
	control(http.MethodPut, encoded)
	status, _, body := request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, oldToken := range []string{provider.Token(), second.Token()} {
		status, _, body := request(t, instance, http.MethodGet, imagesPath, "", map[string]string{"X-Auth-Token": oldToken})
		require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
	assert.Len(t, listControlFixtures(t, instance), 1)
	createControlFixture(t, instance, secondFixtureBody)
	fresh := imageClients(t, authenticate(t, instance), authenticateSecond(t, instance))
	for i, client := range fresh {
		pages, err := images.List(client, images.ListOpts{}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := images.ExtractImages(pages)
		require.NoError(t, err)
		if i == 0 {
			require.Len(t, listed, 1)
			assert.Equal(t, fixtureImageID, listed[0].ID)
		} else {
			assert.Empty(t, listed)
		}
	}
}
