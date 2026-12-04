package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageVersionLiteralConjunctionAndDuplicateLinks(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	clients := imageClients(t, provider, second)
	private := images.ImageVisibilityPrivate
	create := func(client *gophercloud.ServiceClient, distro, version *string) string {
		t.Helper()
		image, err := images.Create(t.Context(), client, images.CreateOpts{Name: "version wire", Visibility: &private}).Extract()
		require.NoError(t, err)
		for field, value := range map[string]*string{"os_distro": distro, "os_version": version} {
			if value == nil {
				continue
			}
			_, err = images.Update(t.Context(), client, image.ID, images.UpdateOpts{
				images.UpdateImageProperty{Op: images.AddOp, Name: field, Value: *value},
			}).Extract()
			require.NoError(t, err)
		}
		return image.ID
	}
	ubuntu, debian, v22, v24, empty := "ubuntu", "debian", "22.04", "24.04", ""
	pair := []string{create(clients[0], &ubuntu, &v22), create(clients[0], &ubuntu, &v22)}
	create(clients[0], &ubuntu, &v24)
	debian22 := create(clients[0], &debian, &v22)
	blank := create(clients[0], &ubuntu, &empty)
	create(clients[0], &ubuntu, nil)
	missingDistro := create(clients[0], nil, &v22)
	foreign := create(clients[1], &ubuntu, &v22)
	literalIDs := map[string]string{}
	for _, version := range []string{"eq:22.04", "in:22.04,24.04", "022.04", "22.4", "22.04 "} {
		literalIDs[version] = create(clients[0], &ubuntu, &version)
	}
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	type pageBody struct {
		Images []images.Image `json:"images"`
		First  string         `json:"first"`
		Next   string         `json:"next"`
	}
	read := func(target string) pageBody {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, target, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page pageBody
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Images)
		return page
	}
	queryFor := func(version string) url.Values {
		return url.Values{"os_distro": {"ubuntu"}, "os_version": {version}, "name": {"version wire"}, "status": {"queued"}}
	}
	ids := func(page pageBody) []string {
		result := make([]string, 0, len(page.Images))
		for _, image := range page.Images {
			result = append(result, image.ID)
		}
		return result
	}
	assert.ElementsMatch(t, pair, ids(read(imagesPath+"?"+queryFor(v22).Encode())))
	assert.Equal(t, []string{blank}, ids(read(imagesPath+"?"+queryFor("").Encode())))
	for version, id := range literalIDs {
		assert.Equal(t, []string{id}, ids(read(imagesPath+"?"+queryFor(version).Encode())), version)
	}
	onlyVersion := queryFor(v22)
	onlyVersion.Del("os_distro")
	versionMatches := append([]string{debian22, missingDistro}, pair...)
	assert.ElementsMatch(t, versionMatches, ids(read(imagesPath+"?"+onlyVersion.Encode())))
	query := queryFor(v22)
	query["os_distro"], query["os_version"] = []string{"debian", "ubuntu"}, []string{"24.04", "22.04"}
	query.Set("limit", "1")
	next := imagesPath + "?" + query.Encode()
	all := []string{}
	for attempt := 0; ; attempt++ {
		require.Less(t, attempt, 4, "pagination must terminate")
		page := read(next)
		all = append(all, ids(page)...)
		first, err := url.Parse(page.First)
		require.NoError(t, err)
		assert.Equal(t, "/v2/images", first.Path)
		assert.Equal(t, []string{"ubuntu"}, first.Query()["os_distro"])
		assert.Equal(t, []string{"22.04"}, first.Query()["os_version"])
		assert.Empty(t, first.Query().Get("marker"))
		if page.Next == "" {
			break
		}
		nextURL, err := url.Parse(page.Next)
		require.NoError(t, err)
		assert.Equal(t, "/v2/images", nextURL.Path)
		assert.Equal(t, []string{"ubuntu"}, nextURL.Query()["os_distro"])
		assert.Equal(t, []string{"22.04"}, nextURL.Query()["os_version"])
		require.NotEmpty(t, page.Images)
		assert.Equal(t, page.Images[len(page.Images)-1].ID, nextURL.Query().Get("marker"))
		next = "/image" + nextURL.RequestURI()
	}
	assert.ElementsMatch(t, pair, all)
	primaryID := tokenProjectID(t, provider)
	status, _, body := request(t, instance, http.MethodPut, "/_sandstack/image/projects/"+primaryID+"/unavailable-list", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, test := range []struct {
		query  string
		status int
	}{
		{"os_distro=ubuntu&os_version=22.04&os_release=22", http.StatusBadRequest},
		{"os_version_min=22", http.StatusBadRequest},
		{"os_version=%zz", http.StatusBadRequest},
		{"os_distro=ubuntu&os_version=22.04&marker=" + missingNetworkMarker, http.StatusBadRequest},
		{"os_distro=ubuntu&os_version=22.04&marker=" + foreign, http.StatusForbidden},
	} {
		status, _, body := request(t, instance, http.MethodGet, imagesPath+"?"+test.query, "", auth)
		require.Equal(t, test.status, status, "%s", body)
	}
	missing := imagesPath + "?" + queryFor("not-present").Encode()
	status, headers, body := request(t, instance, http.MethodGet, missing, "", auth)
	require.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	assert.Equal(t, "no-store", headers.Get("Cache-Control"))
	assert.Equal(t, "Image list is temporarily unavailable.", glanceErrorMessage(t, body))
	assert.Empty(t, read(missing).Images)
}
