package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageFormatUpdatesClearQueuedValuesAndRejectOtherStates(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	ownFixtureImage(t, instance)
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client := imageClients(t, provider)[0]
	private := images.ImageVisibilityPrivate
	created, err := images.Create(t.Context(), client, images.CreateOpts{Name: "format wire", Visibility: &private}).Extract()
	require.NoError(t, err)
	detail := imagesPath + "/" + created.ID
	headers := map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/openstack-images-v2.1-json-patch"}
	patch := func(id, field, value string) (int, http.Header, []byte) {
		t.Helper()
		return request(t, instance, http.MethodPatch, imagesPath+"/"+id,
			fmt.Sprintf(`[{"op":"replace","path":"/%s","value":%s}]`, field, value), headers)
	}
	for _, test := range []struct{ field, value string }{
		{"container_format", `"bare"`}, {"disk_format", `"qcow2"`},
		{"container_format", "null"}, {"disk_format", "null"},
	} {
		status, wireHeaders, body := patch(created.ID, test.field, test.value)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, wireHeaders)
		var image map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &image))
		assert.JSONEq(t, test.value, string(image[test.field]))
		assert.JSONEq(t, `"queued"`, string(image["status"]))
	}
	baseline, err := images.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	for _, field := range []string{"container_format", "disk_format"} {
		for _, value := range []string{`""`, `"unknown-format"`, `"BARE"`, `"QCOW2"`, "true", "1", "[]", "{}"} {
			status, _, body := patch(created.ID, field, value)
			require.Equal(t, http.StatusBadRequest, status, "%s: %s", value, body)
		}
	}
	current, err := images.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, current)
	foreign := map[string]string{"X-Auth-Token": second.Token(), "Content-Type": "application/openstack-images-v2.1-json-patch"}
	payload := `[{"op":"replace","path":"/container_format","value":"bare"}]`
	status, _, body := request(t, instance, http.MethodPatch, detail, payload, foreign)
	require.Equal(t, http.StatusNotFound, status, "%s", body)
	_, err = images.Update(t.Context(), client, created.ID, images.UpdateOpts{
		images.UpdateVisibility{Visibility: images.ImageVisibilityCommunity},
	}).Extract()
	require.NoError(t, err)
	status, _, body = request(t, instance, http.MethodPatch, detail, payload, foreign)
	require.Equal(t, http.StatusForbidden, status, "%s", body)
	for _, test := range []struct{ field, value string }{{"container_format", `"bare"`}, {"disk_format", `"qcow2"`}} {
		status, _, body := patch(created.ID, test.field, test.value)
		require.Equal(t, http.StatusOK, status, "%s", body)
	}
	status, _, body = request(t, instance, http.MethodPut, detail+"/stage", "staged-image-bytes",
		map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/octet-stream"})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	staged, err := images.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	require.Equal(t, images.ImageStatus("uploading"), staged.Status)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body = request(t, instance, http.MethodPut, "/_sandstack/image/images/"+created.ID+"/unavailable-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assertImmutable := func(id string) {
		t.Helper()
		for _, test := range []struct{ field, value string }{
			{"container_format", `"bare"`}, {"disk_format", `"qcow2"`}, {"container_format", "null"}, {"disk_format", "null"},
		} {
			status, wireHeaders, body := patch(id, test.field, test.value)
			require.Equal(t, http.StatusForbidden, status, "%s", body)
			assert.Equal(t, glancePlainErrorType, wireHeaders.Get("Content-Type"))
			assert.Equal(t, "Attribute "+test.field+" can be only replaced for a queued image.", glanceErrorMessage(t, body))
		}
	}
	assertImmutable(created.ID)
	assertImmutable(fixtureImageID)
	active, err := images.Get(t.Context(), client, fixtureImageID).Extract()
	require.NoError(t, err)
	status, _, body = request(t, instance, http.MethodPut, "/_sandstack/image/images/"+fixtureImageID+"/deactivated", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assertImmutable(fixtureImageID)
	deactivated, err := images.Get(t.Context(), client, fixtureImageID).Extract()
	require.NoError(t, err)
	assert.Equal(t, images.ImageStatus("deactivated"), deactivated.Status)
	expected := *active
	expected.Status, expected.UpdatedAt = deactivated.Status, deactivated.UpdatedAt
	assert.Equal(t, &expected, deactivated)
	status, _, body = request(t, instance, http.MethodGet, detail, "", map[string]string{"X-Auth-Token": provider.Token()})
	require.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	current, err = images.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, staged, current)
}
