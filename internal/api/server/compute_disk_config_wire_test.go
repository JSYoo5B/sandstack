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

func TestNovaImageDiskConfigNormalizationWire(t *testing.T) {
	instance := startServer(t, "")
	ownFixtureImage(t, instance)
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "compute 2.1"}
	detail := computePath + "/servers/" + fixtureServerID
	status, _, body := request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var original struct {
		Server map[string]json.RawMessage `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &original))
	originalBody := string(body)
	status, _, body = request(t, instance, http.MethodGet, detail+"/os-instance-actions", "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	originalActions := string(body)
	setProperty := func(op string, value string) {
		t.Helper()
		operation := map[string]any{"op": op, "path": "/auto_disk_config"}
		if op != "remove" {
			operation["value"] = value
		}
		payload, err := json.Marshal([]any{operation})
		require.NoError(t, err)
		status, _, body := request(t, instance, http.MethodPatch, imagesPath+"/"+fixtureImageID, string(payload),
			map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/openstack-images-v2.1-json-patch"})
		require.Equal(t, http.StatusOK, status, "%s", body)
	}
	action := func(mode string) (int, http.Header, []byte) {
		t.Helper()
		rebuild := map[string]any{"imageRef": fixtureImageID}
		if mode != "" {
			rebuild["OS-DCF:diskConfig"] = mode
		}
		payload, err := json.Marshal(map[string]any{"rebuild": rebuild})
		require.NoError(t, err)
		return request(t, instance, http.MethodPost, detail+"/action", string(payload), auth)
	}
	setProperty("add", "\x1cdisabled\x1f")
	status, headers, body := action("AUTO")
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
	assert.Equal(t, "no-store", headers.Get("Cache-Control"))
	assert.JSONEq(t, fmt.Sprintf(`{"badRequest":{"code":400,"message":"Requested image %s has automatic disk resize disabled."}}`, fixtureImageID), string(body))
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, originalBody, string(body))
	status, _, body = request(t, instance, http.MethodGet, detail+"/os-instance-actions", "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, originalActions, string(body))
	status, _, body = request(t, instance, http.MethodPut, "/_sandstack/image/images/"+fixtureImageID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	success := func(mode, want string) {
		t.Helper()
		status, headers, body := action(mode)
		require.Equal(t, http.StatusAccepted, status)
		requireJSON(t, headers)
		var response struct {
			Server struct {
				ID         string `json:"id"`
				DiskConfig string `json:"OS-DCF:diskConfig"`
			} `json:"server"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		assert.Equal(t, fixtureServerID, response.Server.ID)
		assert.Equal(t, want, response.Server.DiskConfig)
		assert.NotEmpty(t, headers.Get("Location"))
		status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var current struct {
			Server map[string]json.RawMessage `json:"server"`
		}
		require.NoError(t, json.Unmarshal(body, &current))
		expected := maps.Clone(original.Server)
		expected["updated"] = current.Server["updated"]
		expected["OS-SRV-USG:launched_at"] = current.Server["OS-SRV-USG:launched_at"]
		modeJSON, err := json.Marshal(want)
		require.NoError(t, err)
		expected["OS-DCF:diskConfig"] = modeJSON
		wanted, err := json.Marshal(map[string]any{"server": expected})
		require.NoError(t, err)
		assert.JSONEq(t, string(wanted), string(body), "ordinary GET exposes the selected mode and preserves unrelated fields")
	}
	success("MANUAL", "MANUAL")
	setProperty("replace", "DİSABLED")
	success("AUTO", "AUTO")
	setProperty("replace", "\x1cYES\x1f")
	success("", "AUTO")
	setProperty("replace", "AUTO")
	success("", "MANUAL")
	setProperty("remove", "")
	success("", "MANUAL")
	status, _, body = request(t, instance, http.MethodGet, imagesPath+"/"+fixtureImageID, "", map[string]string{"X-Auth-Token": provider.Token()})
	require.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	status, _, body = request(t, instance, http.MethodGet, imagesPath+"/"+fixtureImageID, "", map[string]string{"X-Auth-Token": provider.Token()})
	require.Equal(t, http.StatusOK, status, "%s", body)
	var image map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &image))
	assert.NotContains(t, image, "auto_disk_config")
}
