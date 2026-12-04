package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/members"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Gophercloud has no protected field on images.ListOpts; its builder boundary
// permits adding the query while retaining the SDK's remaining options.
type protectedImageListOpts struct {
	images.ListOpts
	Protected *bool
}

func (opts protectedImageListOpts) ToImageListQuery() (string, error) {
	base, err := opts.ListOpts.ToImageListQuery()
	if err != nil {
		return "", err
	}
	query, err := url.ParseQuery(strings.TrimPrefix(base, "?"))
	if err != nil {
		return "", err
	}
	if opts.Protected != nil {
		query.Set("protected", strconv.FormatBool(*opts.Protected))
	}
	return "?" + query.Encode(), nil
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L536-L543
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1855-L1871
func TestGlanceProtectedFiltersValidateOnlyLastExactBooleanAndPreservePageQueries(t *testing.T) {
	f := createProtectedFilterFixtures(t)
	type imagePage struct {
		Images []images.Image `json:"images"`
		First  string         `json:"first"`
		Next   string         `json:"next"`
		Schema string         `json:"schema"`
	}
	read := func(t *testing.T, token, path string) imagePage {
		t.Helper()
		status, headers, body := request(t, f.instance, http.MethodGet, path, "", map[string]string{"X-Auth-Token": token})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page imagePage
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Images)
		assert.Equal(t, "/v2/schemas/images", page.Schema)
		return page
	}
	protected := []images.Image{f.protected, f.community, f.shared}
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []images.Image
	}{
		{"last true", url.Values{"protected": {"false", "true"}}, f.primaryToken, protected},
		{"last false", url.Values{"protected": {"true", "false"}}, f.primaryToken, []images.Image{f.clear}},
		{"foreign visibility", url.Values{"protected": {"true"}}, f.secondaryToken, []images.Image{f.shared}},
		{
			"other selectors AND", url.Values{
				"protected": {"true"}, "owner": {f.protected.Owner}, "name": {"eq:" + f.protected.Name},
				"status": {"eq:queued"}, "container_format": {"eq:bare"}, "disk_format": {`in:"qcow2"`},
			}, f.primaryToken, []images.Image{f.protected},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.query["tag"] = f.clear.Tags
			test.query.Set("owner", f.clear.Owner)
			page := read(t, test.token, imagesPath+"?"+test.query.Encode())
			assert.ElementsMatch(t, test.want, page.Images)
			expected, err := url.ParseQuery(test.query.Encode())
			require.NoError(t, err)
			values := test.query["protected"]
			expected.Set("protected", values[len(values)-1])
			first, err := url.Parse(page.First)
			require.NoError(t, err)
			assert.Equal(t, glanceLinkQuery(expected), first.Query())
		})
	}
	for _, invalid := range []string{"", "TRUE", "1", " true ", "eq:true"} {
		query := url.Values{"protected": {invalid, "true"}, "owner": {f.clear.Owner}, "tag": f.clear.Tags}
		page := read(t, f.primaryToken, imagesPath+"?"+query.Encode())
		assert.ElementsMatch(t, protected, page.Images)
		for _, values := range [][]string{{invalid}, {"true", invalid}} {
			status, _, body := request(t, f.instance, http.MethodGet,
				imagesPath+"?"+url.Values{"protected": values}.Encode(), "", map[string]string{"X-Auth-Token": f.primaryToken})
			require.Equal(t, http.StatusBadRequest, status, "%s", body)
			assert.Equal(t, "Invalid value '"+invalid+"' for 'protected' filter. Valid values are 'true' or 'false'.", glanceErrorMessage(t, body))
		}
	}
	query := url.Values{
		"protected": {"TRUE", "true"}, "owner": {f.clear.Owner},
		"container_format": {"bare"}, "disk_format": {"qcow2"}, "status": {"queued"},
		"tag": f.clear.Tags, "limit": {"1"},
	}
	canonical, err := url.ParseQuery(query.Encode())
	require.NoError(t, err)
	canonical.Set("protected", "true")
	checkLink := func(href, path string, expected url.Values) {
		t.Helper()
		parsed, err := url.Parse(href)
		require.NoError(t, err)
		assert.Empty(t, parsed.Scheme)
		assert.Empty(t, parsed.Host)
		assert.Equal(t, path, parsed.Path)
		assert.Equal(t, glanceLinkQuery(expected), parsed.Query())
	}
	path := imagesPath + "?" + query.Encode()
	matched := []images.Image{}
	terminal := false
	for range 4 {
		page := read(t, f.primaryToken, path)
		checkLink(page.First, "/v2/images", canonical)
		matched = append(matched, page.Images...)
		if page.Next == "" {
			assert.Empty(t, page.Images)
			terminal = true
			break
		}
		require.Len(t, page.Images, 1)
		expected, err := url.ParseQuery(canonical.Encode())
		require.NoError(t, err)
		expected.Set("marker", page.Images[0].ID)
		checkLink(page.Next, "/v2/images", expected)
		path = imagePath + page.Next
	}
	assert.True(t, terminal)
	assert.ElementsMatch(t, protected, matched)
	for _, image := range []images.Image{f.protected, f.clear} {
		status, headers, body := request(t, f.instance, http.MethodGet, imagesPath+"/"+image.ID, "",
			map[string]string{"X-Auth-Token": f.primaryToken})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var fields map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &fields))
		require.Contains(t, fields, "protected")
		assert.JSONEq(t, strconv.FormatBool(image.Protected), string(fields["protected"]))
	}
}

func TestGophercloudSelectsUnprotectedImagesForCleanupWithoutConsumingMetadataFailure(t *testing.T) {
	f := createProtectedFilterFixtures(t)
	up, down := true, false
	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/image/images/"+f.clear.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	list := func(t *testing.T, client *gophercloud.ServiceClient, protected *bool, opts images.ListOpts, want []images.Image) {
		t.Helper()
		pages, err := images.List(client, protectedImageListOpts{ListOpts: opts, Protected: protected}).AllPages(t.Context())
		require.NoError(t, err)
		listed, err := images.ExtractImages(pages)
		require.NoError(t, err)
		assert.ElementsMatch(t, want, listed)
	}
	opts := images.ListOpts{Owner: f.clear.Owner, Tags: f.clear.Tags}
	for _, test := range []struct {
		name      string
		client    *gophercloud.ServiceClient
		protected *bool
		opts      images.ListOpts
		want      []images.Image
	}{
		{"protected own images", f.owner, &up, opts, []images.Image{f.protected, f.community, f.shared}},
		{"cleanup candidates", f.owner, &down, opts, []images.Image{f.clear}},
		{"foreign default visibility", f.consumer, &up, opts, []images.Image{f.shared}},
		{
			"foreign explicit visibility", f.consumer, &up,
			images.ListOpts{Owner: f.clear.Owner, Visibility: images.ImageVisibility("all"), Tags: f.clear.Tags},
			[]images.Image{f.community, f.shared},
		},
		{"foreign private remains hidden", f.owner, &up, images.ListOpts{Owner: f.foreign.Owner}, []images.Image{}},
	} {
		t.Run(test.name, func(t *testing.T) { list(t, test.client, test.protected, test.opts, test.want) })
	}
	status, _, body = request(t, f.instance, http.MethodGet, imagesPath+"?protected=TRUE", "",
		map[string]string{"X-Auth-Token": f.primaryToken})
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.Equal(t, "Invalid value 'TRUE' for 'protected' filter. Valid values are 'true' or 'false'.", glanceErrorMessage(t, body))
	protected, err := images.Update(t.Context(), f.owner, f.clear.ID, images.UpdateOpts{
		images.ReplaceImageProtected{NewProtected: true},
	}).Extract()
	require.NoError(t, err)
	want := f.clear
	want.Protected, want.UpdatedAt = true, protected.UpdatedAt
	assert.Equal(t, &want, protected)
	t.Run("protection removes cleanup candidate", func(t *testing.T) { list(t, f.owner, &down, opts, []images.Image{}) })
	t.Run("updated protected list", func(t *testing.T) {
		list(t, f.owner, &up, opts, []images.Image{f.protected, f.community, f.shared, *protected})
	})
	err = images.Delete(t.Context(), f.owner, f.clear.ID).ExtractErr()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = images.Get(t.Context(), f.owner, f.clear.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(t.Context(), f.owner, f.clear.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, protected, recovered)
	unprotected, err := images.Update(t.Context(), f.owner, f.clear.ID, images.UpdateOpts{
		images.ReplaceImageProtected{NewProtected: false},
	}).Extract()
	require.NoError(t, err)
	want.Protected, want.UpdatedAt = false, unprotected.UpdatedAt
	assert.Equal(t, &want, unprotected)
	t.Run("unprotected cleanup candidate", func(t *testing.T) { list(t, f.owner, &down, opts, []images.Image{*unprotected}) })
	require.NoError(t, images.Delete(t.Context(), f.owner, f.clear.ID).ExtractErr())
	t.Run("cleanup completed", func(t *testing.T) { list(t, f.owner, &down, opts, []images.Image{}) })
	_, err = images.Get(t.Context(), f.owner, f.clear.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

type protectedFilterFixtures struct {
	instance                                     *httptest.Server
	owner, consumer                              *gophercloud.ServiceClient
	primaryToken, secondaryToken                 string
	protected, clear, community, shared, foreign images.Image
}

func createProtectedFilterFixtures(t *testing.T) protectedFilterFixtures {
	t.Helper()
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	clients := imageClients(t, provider, second)
	create := func(client *gophercloud.ServiceClient, name string, visibility images.ImageVisibility, protected bool) images.Image {
		t.Helper()
		created, err := images.Create(t.Context(), client, images.CreateOpts{
			Name: name, Visibility: &visibility, Protected: &protected, ContainerFormat: "bare", DiskFormat: "qcow2",
		}).Extract()
		require.NoError(t, err)
		assert.Equal(t, protected, created.Protected)
		tagged, err := images.Update(t.Context(), client, created.ID, images.UpdateOpts{
			images.ReplaceImageTags{NewTags: []string{"cleanup%2F+", "image filter"}},
		}).Extract()
		require.NoError(t, err)
		return *tagged
	}
	f := protectedFilterFixtures{
		instance: instance, owner: clients[0], consumer: clients[1], primaryToken: provider.Token(), secondaryToken: second.Token(),
		protected: create(clients[0], "protected private", images.ImageVisibilityPrivate, true),
		clear:     create(clients[0], "cleanup private", images.ImageVisibilityPrivate, false),
		community: create(clients[0], "protected community", images.ImageVisibilityCommunity, true),
		shared:    create(clients[0], "protected shared", images.ImageVisibilityShared, true),
		foreign:   create(clients[1], "foreign protected", images.ImageVisibilityPrivate, true),
	}
	_, err := members.Create(t.Context(), f.owner, f.shared.ID, f.foreign.Owner).Extract()
	require.NoError(t, err)
	_, err = members.Update(t.Context(), f.consumer, f.shared.ID, f.foreign.Owner, members.UpdateOpts{Status: "accepted"}).Extract()
	require.NoError(t, err)
	return f
}
