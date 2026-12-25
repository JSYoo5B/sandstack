package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageActivationWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	ownFixtureImage(t, instance)
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}
	otherAuth := map[string]string{"X-Auth-Token": authenticateSecond(t, instance).Token()}
	type imageState struct {
		Status    string `json:"status"`
		UpdatedAt string `json:"updated_at"`
	}
	create := func(visibility string) string {
		t.Helper()
		status, _, data := request(t, instance, http.MethodPost, imagesPath,
			`{"name":"activation","visibility":"`+visibility+`"}`, auth)
		require.Equal(t, http.StatusCreated, status, "%s", data)
		var image struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(data, &image))
		return image.ID
	}
	read := func(id string) imageState {
		t.Helper()
		status, _, data := request(t, instance, http.MethodGet, imagesPath+"/"+id, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", data)
		var image imageState
		require.NoError(t, json.Unmarshal(data, &image))
		return image
	}
	actionPath := func(id, action string) string {
		return imagesPath + "/" + id + "/actions/" + action
	}
	fixture := imagesPath + "/" + fixtureImageID
	baseline := read(fixtureImageID)
	require.Equal(t, "active", baseline.Status)
	waitForImageSecond(t)

	// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_actions.py#L46-L111
	status, _, body := request(t, instance, http.MethodPost, actionPath(fixtureImageID, "deactivate"), "", auth)

	assert.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	deactivated := read(fixtureImageID)
	assert.Equal(t, "deactivated", deactivated.Status)
	assert.NotEqual(t, baseline.UpdatedAt, deactivated.UpdatedAt)

	status, _, body = request(t, instance, http.MethodPost, actionPath(fixtureImageID, "deactivate"), "", auth)

	assert.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, deactivated, read(fixtureImageID))

	// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L490-L497
	status, _, body = request(t, instance, http.MethodGet, fixture+"/file", "", auth)
	listStatus, _, listBody := request(t, instance, http.MethodGet, imagesPath+"?status=deactivated", "", auth)

	assert.Equal(t, http.StatusForbidden, status, "%s", body)
	require.Equal(t, http.StatusOK, listStatus, "%s", listBody)
	assert.Contains(t, string(listBody), fixtureImageID)

	status, _, body = request(t, instance, http.MethodPost, actionPath(fixtureImageID, "reactivate"), "", auth)

	assert.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	reactivated := read(fixtureImageID)
	assert.Equal(t, "active", reactivated.Status)

	status, _, body = request(t, instance, http.MethodPost, actionPath(fixtureImageID, "reactivate"), "", auth)
	downloadStatus, _, _ := request(t, instance, http.MethodGet, fixture+"/file", "", auth)

	assert.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, reactivated, read(fixtureImageID))
	assert.Equal(t, http.StatusOK, downloadStatus)

	community := create("community")
	private := create("private")
	const missing = "00000000-0000-4000-8000-000000000000"
	queuedBefore := read(private)

	// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/wsgi.py#L503-L509
	// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/__init__.py#L67-L74
	// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/policy.py#L176-L196
	// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/domain/__init__.py#L257-L281
	for _, test := range []struct {
		name    string
		path    string
		body    string
		headers map[string]string
		status  int
		message string
	}{
		{"deactivate with body", actionPath(missing, "deactivate"), `{}`, auth,
			http.StatusBadRequest, "A body is not expected with this request."},
		{"reactivate with body", actionPath(fixtureImageID, "reactivate"), `{}`, auth,
			http.StatusBadRequest, "A body is not expected with this request."},
		{"deactivate unknown image", actionPath(missing, "deactivate"), "", auth,
			http.StatusNotFound, "No image found with ID " + missing},
		{"reactivate hidden image", actionPath(private, "reactivate"), "", otherAuth,
			http.StatusNotFound, "No image found with ID " + private},
		{"deactivate visible image", actionPath(community, "deactivate"), "", otherAuth,
			http.StatusForbidden, "You are not authorized to complete deactivate action."},
		{"reactivate visible image", actionPath(community, "reactivate"), "", otherAuth,
			http.StatusForbidden, "You are not authorized to complete reactivate action."},
		{"deactivate queued image", actionPath(private, "deactivate"), "", auth,
			http.StatusForbidden, "Not allowed to deactivate image in status 'queued'"},
		{"reactivate queued image", actionPath(private, "reactivate"), "", auth,
			http.StatusForbidden, "Not allowed to reactivate image in status 'queued'"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodPost, test.path, test.body, test.headers)

			assert.Equal(t, test.status, status, "%s", body)
			assert.Equal(t, test.message, glanceErrorMessage(t, body))
		})
	}
	assert.Equal(t, reactivated, read(fixtureImageID))
	assert.Equal(t, queuedBefore, read(private))

	// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/router.py#L456-L474
	status, headers, body := request(t, instance, http.MethodGet, actionPath(fixtureImageID, "deactivate"), "", auth)

	assert.Equal(t, http.StatusMethodNotAllowed, status, "%s", body)
	assert.Equal(t, "POST", headers.Get("Allow"))
}
