package server_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These project failure URLs are SandStack controls. ADRs 0008/0009 require
// deterministic transitions observed through real clients; they are not Cinder APIs.
func TestGophercloudRetriesFilteredVolumePagesAfterOneProjectListFailure(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	endpoint := gophercloud.EndpointOpts{Region: "RegionOne"}
	client, err := openstack.NewBlockStorageV3(provider, endpoint)
	require.NoError(t, err)
	secondary, err := openstack.NewBlockStorageV3(second, endpoint)
	require.NoError(t, err)
	ctx := t.Context()
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	created := make([]volumes.Volume, 0, 2)
	for range 2 {
		volume, err := volumes.Create(ctx, client, volumes.CreateOpts{Name: "list retry", Size: 1}, nil).Extract()
		require.NoError(t, err)
		status, _, body := request(t, instance, http.MethodPut, volumeCompleteCreatePath(volume.ID), "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		available, err := volumes.Get(ctx, client, volume.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, "available", available.Status)
		created = append(created, *available)
	}
	opts := volumes.ListOpts{Name: "list retry", Status: "available", Limit: 1, Sort: "id:asc"}
	pages, err := volumes.List(client, opts).AllPages(ctx)
	require.NoError(t, err)
	baseline, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)
	assert.ElementsMatch(t, created, baseline)
	control := "/_sandstack/volume/projects/" + volumeProjectID(t, provider) + "/unavailable-list"
	for range 2 {
		status, _, body := request(t, instance, http.MethodPut, control, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Empty(t, body)
	}
	metadata, err := volumes.Get(ctx, client, created[0].ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &created[0], metadata)
	pages, err = volumes.List(secondary, opts).AllPages(ctx)
	require.NoError(t, err)
	foreign, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)
	assert.Empty(t, foreign)

	_, err = volumes.List(client, opts).AllPages(ctx)

	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	pages, err = volumes.List(client, opts).AllPages(ctx)
	require.NoError(t, err)
	recovered, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)
	assert.Equal(t, baseline, recovered)
	pages, err = volumes.List(client, opts).AllPages(ctx)
	require.NoError(t, err)
	repeated, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)
	assert.Equal(t, baseline, repeated, "two arms preserve one pending failure")
	metadata, err = volumes.Get(ctx, client, created[0].ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &created[0], metadata)
}

func TestVolumeListFailureControlsRespectValidationCancellationAndReset(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	primaryID, secondaryID := volumeProjectID(t, provider), volumeProjectID(t, second)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	encodedID := fmt.Sprintf("%%%02X%s", secondaryID[0], secondaryID[1:])
	encoded := "/_sandstack/volume/projects/" + encodedID + "/unavailable-list"
	doubled := "/_sandstack/volume/projects/" + fmt.Sprintf("%%25%02X%s", secondaryID[0], secondaryID[1:]) + "/unavailable-list"
	primaryControl := "/_sandstack/volume/projects/" + primaryID + "/unavailable-list"
	listPath := volumePath + "/" + secondaryID + "/volumes/detail"
	primaryList := volumePath + "/" + primaryID + "/volumes/detail"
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
			Volumes []volumes.Volume `json:"volumes"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Volumes)
		assert.Empty(t, page.Volumes)
	}
	assertUnavailable := func(path string) {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, path, "", secondaryAuth)
		require.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
		requireJSON(t, headers)
		assert.Equal(t, "no-store", headers.Get("Cache-Control"))
		assert.Empty(t, headers.Get("Retry-After"))
		assert.Empty(t, headers.Get("WWW-Authenticate"))
		assert.JSONEq(t, `{"serviceUnavailable":{"code":503,"message":"Volume list is temporarily unavailable."}}`, string(body))
	}
	unauthorized := func(method, mode string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, instance.URL+encoded, nil)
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
	assertEmptyList(listPath)
	// A created project can arm a failure even before it owns any volumes.
	for range 2 {
		control(http.MethodPut, encoded)
	}
	for _, mode := range []string{"missing", "wrong", "duplicate"} {
		unauthorized(http.MethodDelete, mode)
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		for _, path := range []string{doubled, "/_sandstack/volume/projects/not-a-project/unavailable-list"} {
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
		{listPath, "", http.StatusUnauthorized},
		{listPath, "invalid-token", http.StatusUnauthorized},
		{listPath, unscoped.Token(), http.StatusForbidden},
		{primaryList, second.Token(), http.StatusBadRequest},
		{listPath + "?name=%zz", second.Token(), http.StatusBadRequest},
		{listPath + "?limit=-1", second.Token(), http.StatusBadRequest},
		{listPath + "?sort=id:desc", second.Token(), http.StatusBadRequest},
		{listPath + "?marker=" + missingVolumeMarker, second.Token(), http.StatusNotFound},
		{listPath + "?marker=" + fixtureVolumeID, second.Token(), http.StatusNotFound},
	} {
		status, _, body := request(t, instance, http.MethodGet, test.path, "", map[string]string{"X-Auth-Token": test.token})
		require.Equal(t, test.status, status, "%s", body)
	}
	for _, version := range []struct {
		value  string
		status int
	}{
		{"volume not-a-version", http.StatusBadRequest}, {"volume 3.45", http.StatusNotAcceptable},
	} {
		status, _, body := request(t, instance, http.MethodGet, listPath, "", map[string]string{
			"X-Auth-Token": second.Token(), "OpenStack-API-Version": version.value,
		})
		require.Equal(t, version.status, status, "%s", body)
	}
	primary, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	metadata, err := volumes.Get(t.Context(), primary, fixtureVolumeID).Extract()
	require.NoError(t, err)
	pages, err := volumes.List(primary, volumes.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)
	primaryVolumes, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)
	assert.Equal(t, []volumes.Volume{*metadata}, primaryVolumes)
	assertUnavailable(listPath + "?limit=0&name=absent")
	assertEmptyList(listPath + "?limit=0&name=absent")
	control(http.MethodPut, encoded)
	assertUnavailable(listPath + "?name=absent")
	assertEmptyList(listPath + "?name=absent")
	control(http.MethodPut, encoded)
	for range 2 {
		control(http.MethodDelete, encoded)
	}
	assertEmptyList(listPath)
	// Identically scoped controls belong to separate services.
	control(http.MethodPut, "/_sandstack/image/projects/"+secondaryID+"/unavailable-list")
	control(http.MethodPut, encoded)
	assertUnavailable(listPath)
	imageClient := imageClients(t, second)[0]
	_, err = images.List(imageClient, images.ListOpts{}).AllPages(t.Context())
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	_, err = images.List(imageClient, images.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)
	assertEmptyList(listPath)
	control(http.MethodPut, primaryControl)
	control(http.MethodPut, encoded)
	status, _, body := request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, oldToken := range []string{provider.Token(), second.Token()} {
		status, _, body := request(t, instance, http.MethodGet, listPath, "", map[string]string{"X-Auth-Token": oldToken})
		require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
	assert.Len(t, listControlFixtures(t, instance), 1)
	createControlFixture(t, instance, secondFixtureBody)
	for i, fresh := range []*gophercloud.ProviderClient{authenticate(t, instance), authenticateSecond(t, instance)} {
		client, err := openstack.NewBlockStorageV3(fresh, gophercloud.EndpointOpts{Region: "RegionOne"})
		require.NoError(t, err)
		pages, err := volumes.List(client, volumes.ListOpts{}).AllPages(t.Context())
		require.NoError(t, err)
		listed, err := volumes.ExtractVolumes(pages)
		require.NoError(t, err)
		if i == 0 {
			require.Len(t, listed, 1)
			assert.Equal(t, fixtureVolumeID, listed[0].ID)
		} else {
			assert.Empty(t, listed)
		}
	}
}
