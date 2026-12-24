package server_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImagePropertyWireGuardsAndQuota(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client := imageClients(t, provider)[0]
	private := images.ImageVisibilityPrivate
	created, err := images.Create(t.Context(), client, images.CreateOpts{Name: "property wire", Visibility: &private}).Extract()
	require.NoError(t, err)
	detail := imagesPath + "/" + created.ID
	headers := map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/openstack-images-v2.1-json-patch"}
	patch := func(op, name string, value any, includeValue bool) (int, http.Header, []byte) {
		t.Helper()
		operation := map[string]any{"op": op, "path": "/" + name}
		if includeValue {
			operation["value"] = value
		}
		payload, err := json.Marshal([]any{operation})
		require.NoError(t, err)
		return request(t, instance, http.MethodPatch, detail, string(payload), headers)
	}
	status, _, body := patch("add", "role", "guest%2Fos+v1", true)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var wire map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &wire))
	assert.JSONEq(t, `"guest%2Fos+v1"`, string(wire["role"]))
	for _, name := range []string{
		"helper", "member", "delete", "deactivate", "reactivate", "set_data", "get_data", "repo",
	} {
		status, _, body := patch("add", name, "blocked", true)
		require.Equal(t, http.StatusOK, status, "%s: %s", name, body)
	}
	// The accepted updates above move updated_at, so the comparison starts here.
	baseline, err := images.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	for _, value := range []any{nil, true, 1, []any{}, map[string]any{}} {
		status, _, body := patch("replace", "role", value, true)
		require.Equal(t, http.StatusBadRequest, status, "%s", body)
	}
	for _, payload := range []string{
		`[{"op":"add","path":"/role"}]`,
		`[{"op":"replace","path":"/role"}]`,
	} {
		status, _, body := request(t, instance, http.MethodPatch, detail, payload, headers)
		require.Equal(t, http.StatusBadRequest, status, "%s", body)
	}
	for want, names := range map[int][]string{
		http.StatusBadRequest:          {"role/kind", "locations"},
		http.StatusInternalServerError: {"base", "image_id", "extra_properties", "__class__"},
	} {
		for _, name := range names {
			status, _, body := patch("add", name, "blocked", true)
			require.Equal(t, want, status, "%s: %s", name, body)
		}
	}
	for _, test := range []struct{ name, reason string }{
		{"created_at", "read-only"}, {"updated_at", "read-only"}, {"status", "read-only"}, {"checksum", "read-only"},
		{"size", "read-only"}, {"virtual_size", "read-only"}, {"direct_url", "read-only"}, {"self", "read-only"},
		{"file", "read-only"}, {"schema", "read-only"}, {"id", "read-only"}, {"os_hash_algo", "read-only"}, {"os_hash_value", "read-only"},
		{"location", "reserved"}, {"deleted", "reserved"}, {"deleted_at", "reserved"}, {"os_glance", "reserved"}, {"os_glancex", "reserved"},
	} {
		for _, op := range []string{"add", "replace", "remove"} {
			status, wireHeaders, body := patch(op, test.name, "blocked", op != "remove")
			require.Equal(t, http.StatusForbidden, status, "%s: %s", test.name, body)
			assert.Equal(t, glancePlainErrorType, wireHeaders.Get("Content-Type"))
			assert.Equal(t, fmt.Sprintf("Attribute '%s' is %s.", test.name, test.reason), glanceErrorMessage(t, body))
		}
	}
	current, err := images.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, current)
	foreign := map[string]string{"X-Auth-Token": second.Token(), "Content-Type": "application/openstack-images-v2.1-json-patch"}
	payload := `[{"op":"add","path":"/role","value":"foreign"}]`
	status, _, body = request(t, instance, http.MethodPatch, detail, payload, foreign)
	require.Equal(t, http.StatusNotFound, status, "%s", body)
	_, err = images.Update(t.Context(), client, created.ID, images.UpdateOpts{images.UpdateVisibility{Visibility: images.ImageVisibilityCommunity}}).Extract()
	require.NoError(t, err)
	status, _, body = request(t, instance, http.MethodPatch, detail, payload, foreign)
	require.Equal(t, http.StatusForbidden, status, "%s", body)

	// Native default: one role plus 127 new keys reaches the 128-property quota.
	for i := range 127 {
		status, _, body := patch("add", fmt.Sprintf("prop_%03d", i), "value", true)
		require.Equal(t, http.StatusOK, status, "%s", body)
	}
	atLimit, err := images.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	require.Len(t, userProperties(atLimit), 128)
	status, _, body = request(t, instance, http.MethodPut, "/_sandstack/image/images/"+created.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, wireHeaders, body := patch("add", "one_more", "blocked", true)
	require.Equal(t, http.StatusRequestEntityTooLarge, status, "%s", body)
	assert.Equal(t, glancePlainErrorType, wireHeaders.Get("Content-Type"))
	assert.Equal(t, "The limit has been exceeded on the number of allowed image properties. Attempted: 129, Maximum: 128", glanceErrorMessage(t, body))
	pages, err := images.List(client, images.ListOpts{ID: created.ID}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := images.ExtractImages(pages)
	require.NoError(t, err)
	assert.Equal(t, []images.Image{*atLimit}, listed)
	status, _, body = patch("add", "role", "overwritten", true)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, _, body = patch("remove", "prop_000", nil, false)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, _, body = patch("add", "one_more", "allowed", true)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, _, body = request(t, instance, http.MethodGet, detail, "", map[string]string{"X-Auth-Token": provider.Token()})
	require.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	current, err = images.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	assert.Len(t, userProperties(current), 128)
	assert.Equal(t, "overwritten", current.Properties["role"])
	assert.Equal(t, "allowed", current.Properties["one_more"])
	assert.NotContains(t, current.Properties, "prop_000")
}

func userProperties(image *images.Image) map[string]any {
	properties := maps.Clone(image.Properties)
	delete(properties, "os_hash_algo")
	delete(properties, "os_hash_value")
	return properties
}
