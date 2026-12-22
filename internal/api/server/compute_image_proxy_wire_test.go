package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type proxyImageList struct {
	Images []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Status   string `json:"status"`
		Progress int    `json:"progress"`
		Links    []struct {
			Rel  string `json:"rel"`
			Href string `json:"href"`
		} `json:"links"`
	} `json:"images"`
	Links []struct {
		Href string `json:"href"`
	} `json:"images_links"`
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/images.py
func TestNovaImageProxyListsAndShowsImages(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	list := func(path string) proxyImageList {
		t.Helper()
		status, _, body := computeCall(t, instance, member, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		var listed proxyImageList
		require.NoError(t, json.Unmarshal(body, &listed))
		return listed
	}

	all := list("/images")
	require.NotEmpty(t, all.Images)
	first := all.Images[0]
	detailed := list("/images/detail?status=ACTIVE&limit=1")

	require.Len(t, first.Links, 3)
	assert.Contains(t, first.Links[2].Href, "/image/images/"+first.ID)
	require.Len(t, detailed.Images, 1)
	assert.Equal(t, "ACTIVE", detailed.Images[0].Status)
	assert.Equal(t, 100, detailed.Images[0].Progress)
	require.Len(t, detailed.Links, 1)
	assert.Contains(t, detailed.Links[0].Href, "/images/detail?limit=1&marker="+detailed.Images[0].ID)
	assert.Empty(t, list("/images?name=absent").Images)
	assert.Empty(t, list("/images?minRam=999999").Images)

	status, _, body := computeCall(t, instance, member, http.MethodGet, "/images/"+first.ID, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"OS-EXT-IMG-SIZE:size"`)
	status, _, body = computeCall(t, instance, member, http.MethodGet, "/images/absent", "")
	require.Equal(t, http.StatusNotFound, status, "%s", body)
	assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"Image not found."}}`, string(body))
	status, _, body = computeCall(t, instance, member, http.MethodGet, "/images?limit=x", "")
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	status, _, body = computeCall(t, instance, member, http.MethodGet, "/images?marker=absent", "")
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
}

// https://github.com/openstack/python-glanceclient/blob/616dbd4bba8b36100dae6e3307426376af814d2b/glanceclient/v2/images.py#L84-L181
func TestNovaImageProxyListsNewestImagesFirst(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	for _, name := range []string{"a-older", "z-newer"} {
		waitForImageSecond(t)
		status, _, body := request(t, instance, http.MethodPost, "/image/v2/images", `{"name":"`+name+`"}`,
			map[string]string{"X-Auth-Token": member})
		require.Equal(t, http.StatusCreated, status, "%s", body)
	}

	status, _, body := computeCall(t, instance, member, http.MethodGet, "/images?limit=2", "")

	require.Equal(t, http.StatusOK, status, "%s", body)
	var listed proxyImageList
	require.NoError(t, json.Unmarshal(body, &listed))
	require.Len(t, listed.Images, 2)
	assert.Equal(t, []string{"z-newer", "a-older"}, []string{listed.Images[0].Name, listed.Images[1].Name})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/image_metadata.py
func TestNovaImageProxyMetadataAndDelete(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	status, _, body := request(t, instance, http.MethodPost, "/image/v2/images", `{"name":"proxied"}`,
		map[string]string{"X-Auth-Token": member})
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	image := "/images/" + created.ID
	call := func(method, path, content string, want int) string {
		t.Helper()
		status, _, body := computeCall(t, instance, member, method, image+path, content)
		require.Equal(t, want, status, "%s %s: %s", method, path, body)
		return string(body)
	}

	call(http.MethodPost, "/metadata", `{"metadata":{"a":"1"}}`, http.StatusOK)
	assert.JSONEq(t, `{"metadata":{"a":"1","b":"2"}}`,
		call(http.MethodPost, "/metadata", `{"metadata":{"b":"2"}}`, http.StatusOK))
	assert.JSONEq(t, `{"meta":{"a":"3"}}`, call(http.MethodPut, "/metadata/a", `{"meta":{"a":"3"}}`, http.StatusOK))
	assert.JSONEq(t, `{"meta":{"a":"3"}}`, call(http.MethodGet, "/metadata/a", "", http.StatusOK))
	call(http.MethodPut, "/metadata/a", `{"meta":{"b":"3"}}`, http.StatusBadRequest)
	call(http.MethodPut, "/metadata/a", `{"meta":{}}`, http.StatusBadRequest)
	call(http.MethodGet, "/metadata/absent", "", http.StatusNotFound)
	call(http.MethodDelete, "/metadata/b", "", http.StatusNoContent)
	assert.Contains(t, call(http.MethodDelete, "/metadata/b", "", http.StatusNotFound), "Invalid metadata key")
	assert.JSONEq(t, `{"metadata":{"c":"4"}}`,
		call(http.MethodPut, "/metadata", `{"metadata":{"c":"4"}}`, http.StatusOK))
	assert.JSONEq(t, `{"metadata":{"c":"4"}}`, call(http.MethodGet, "/metadata", "", http.StatusOK))
	call(http.MethodDelete, "", "", http.StatusNoContent)
	call(http.MethodGet, "", "", http.StatusNotFound)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/api_version_request.py
func TestNovaImageProxyVersionLimits(t *testing.T) {
	call := hostAdminCall(t)
	tests := []struct {
		method, path, version string
		status                int
	}{
		{http.MethodGet, "/images", "2.35", http.StatusOK},
		{http.MethodGet, "/images", "2.36", http.StatusNotFound},
		{http.MethodDelete, "/images/a", "2.36", http.StatusNotFound},
		{http.MethodGet, "/images/a/metadata", "2.39", http.StatusNotFound},
		{http.MethodPost, "/images/a/metadata", "2.39", http.StatusNotFound},
	}
	for _, test := range tests {
		status, body := call(test.method, test.path, test.version, "")

		assert.Equal(t, test.status, status, "%s %s %s", test.path, test.version, body)
	}
}
