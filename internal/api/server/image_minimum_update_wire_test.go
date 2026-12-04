package server_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageMinimumUpdatesWireValidationAndOwnership(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	detail := imagesPath + "/" + fixtureImageID
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	patchHeaders := map[string]string{
		"X-Auth-Token": provider.Token(), "Content-Type": "application/openstack-images-v2.1-json-patch",
	}
	status, _, body := request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var current map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &current))
	update := func(field, raw, canonical string) {
		t.Helper()
		payload := fmt.Sprintf(`[{"op":"replace","path":"/%s","value":%s}]`, field, raw)
		status, headers, body := request(t, instance, http.MethodPatch, detail, payload, patchHeaders)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var actual map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &actual))
		expected := maps.Clone(current)
		expected[field] = json.RawMessage(canonical)
		expected["updated_at"] = actual["updated_at"]
		wanted, err := json.Marshal(expected)
		require.NoError(t, err)
		assert.JSONEq(t, string(wanted), string(body))
		current = actual
	}
	for _, field := range []string{"min_disk", "min_ram"} {
		for _, test := range []struct{ raw, canonical string }{
			{"2", "2"}, {"3.0", "3"}, {"4e0", "4"}, {"-0.0", "0"}, {"0", "0"},
		} {
			update(field, test.raw, test.canonical)
		}
		update(field, "7", "7")
		unchanged, _ := json.Marshal(current)
		update(field, "7", "7")
		repeated, _ := json.Marshal(current)
		assert.JSONEq(t, string(unchanged), string(repeated), "same-value update preserves updated_at")
		for _, raw := range []string{"null", `"1"`, "true", "false", "1.5", "-0.5", "{}", "[]", "1e309", "9223372036854775808"} {
			payload := fmt.Sprintf(`[{"op":"replace","path":"/%s","value":%s}]`, field, raw)
			status, _, body := request(t, instance, http.MethodPatch, detail, payload, patchHeaders)
			require.Equal(t, http.StatusBadRequest, status, "%s: %s", raw, body)
		}
		for _, test := range []struct{ raw, repr string }{
			{"-1", "-1"}, {"-1.0", "-1.0"}, {"-1e0", "-1.0"}, {"-1e20", "-1e+20"},
			{"-999999999999999999999999", "-999999999999999999999999"},
		} {
			payload := fmt.Sprintf(`[{"op":"replace","path":"/%s","value":%s}]`, field, test.raw)
			status, headers, body := request(t, instance, http.MethodPatch, detail, payload, patchHeaders)
			require.Equal(t, http.StatusBadRequest, status, "%s", body)
			assert.Equal(t, glancePlainErrorType, headers.Get("Content-Type"))
			assert.Equal(t, fmt.Sprintf("Invalid value '%s' for parameter '%s': Cannot be a negative value", test.repr, field), glanceErrorMessage(t, body))
		}
	}
	expected, _ := json.Marshal(current)
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, string(expected), string(body), "rejected updates leave all fields unchanged")
	foreign := map[string]string{
		"X-Auth-Token": second.Token(), "Content-Type": "application/openstack-images-v2.1-json-patch",
	}
	payload := `[{"op":"replace","path":"/min_disk","value":99}]`
	status, _, body = request(t, instance, http.MethodPatch, detail, payload, foreign)
	require.Equal(t, http.StatusNotFound, status, "%s", body)
	update("visibility", `"community"`, `"community"`)
	status, _, body = request(t, instance, http.MethodPatch, detail, payload, foreign)
	require.Equal(t, http.StatusForbidden, status, "%s", body)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body = request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+fixtureImageID+"/unavailable-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	update("min_disk", "0", "0")
	update("min_ram", "0", "0")
	status, _, body = request(t, instance, http.MethodPatch, detail, payload, foreign)
	require.Equal(t, http.StatusForbidden, status, "%s", body)
	status, _, body = request(t, instance, http.MethodGet, imagesPath, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var page struct {
		Images []json.RawMessage `json:"images"`
	}
	require.NoError(t, json.Unmarshal(body, &page))
	require.Len(t, page.Images, 1)
	expected, _ = json.Marshal(current)
	assert.JSONEq(t, string(expected), string(page.Images[0]))
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, string(expected), string(body))
}
