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
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/members"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Gophercloud v2.15.0's generic query encoder omits int64 fields. Keep its
// image options and explicitly serialize the nonzero size bounds at the SDK boundary.
type imageSizeListOpts struct{ images.ListOpts }

func (opts imageSizeListOpts) ToImageListQuery() (string, error) {
	base, err := opts.ListOpts.ToImageListQuery()
	if err != nil {
		return "", err
	}
	query, err := url.ParseQuery(strings.TrimPrefix(base, "?"))
	if err != nil {
		return "", err
	}
	if opts.SizeMin != 0 {
		query.Set("size_min", strconv.FormatInt(opts.SizeMin, 10))
	}
	if opts.SizeMax != 0 {
		query.Set("size_max", strconv.FormatInt(opts.SizeMax, 10))
	}
	return "?" + query.Encode(), nil
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L521-L540
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L407-L427
func TestGophercloudFiltersKnownImageSizesWithoutConsumingMetadataFailure(t *testing.T) {
	f := createImageSizeFixtures(t)
	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/image/images/"+f.short.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, test := range []struct {
		name   string
		client *gophercloud.ServiceClient
		opts   images.ListOpts
		want   []images.Image
	}{
		{"inclusive range includes staged", f.owner, images.ListOpts{SizeMin: 515, SizeMax: 517}, []images.Image{f.short, f.staged}},
		{"maximum includes empty upload", f.owner, images.ListOpts{SizeMax: 515}, []images.Image{f.empty, f.short}},
		{"minimum", f.owner, images.ListOpts{SizeMin: 517}, []images.Image{f.staged, f.long}},
		{"negative minimum allowed", f.owner, images.ListOpts{SizeMin: -1, SizeMax: 515}, []images.Image{f.empty, f.short}},
		{"negative maximum", f.owner, images.ListOpts{SizeMax: -1}, []images.Image{}},
		{"reversed bounds", f.owner, images.ListOpts{SizeMin: 519, SizeMax: 515}, []images.Image{}},
		{
			"other selectors across pages", f.owner, images.ListOpts{
				SizeMin: 515, SizeMax: 519, ContainerFormat: "bare", DiskFormat: "qcow2", Limit: 1,
			}, []images.Image{f.short, f.staged, f.long},
		},
		{
			"foreign shared empty visible", f.consumer, images.ListOpts{SizeMax: 513},
			[]images.Image{f.empty},
		},
		{
			"community explicitly visible", f.consumer,
			images.ListOpts{SizeMin: 513, SizeMax: 519, Visibility: images.ImageVisibility("all")},
			[]images.Image{f.long},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.opts.Owner, test.opts.Tags = f.short.Owner, f.short.Tags
			pages, err := images.List(test.client, imageSizeListOpts{test.opts}).AllPages(t.Context())
			require.NoError(t, err)
			listed, err := images.ExtractImages(pages)
			require.NoError(t, err)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	status, _, body = request(t, f.instance, http.MethodGet, imagesPath+"?size_min=abc", "",
		map[string]string{"X-Auth-Token": f.primaryToken})
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.Equal(t, "Unable to filter on a range with a non-numeric value.", glanceErrorMessage(t, body))
	_, err := images.Get(t.Context(), f.owner, f.short.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(t.Context(), f.owner, f.short.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.short, recovered)
	require.NoError(t, imagedata.Upload(t.Context(), f.owner, f.unknown.ID, strings.NewReader(qcow2Text("xx"))).ExtractErr())
	known, err := images.Get(t.Context(), f.owner, f.unknown.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, int64(514), known.SizeBytes)
	assert.NotEmpty(t, known.Checksum)
	pages, err := images.List(f.owner, imageSizeListOpts{images.ListOpts{
		SizeMin: 513, SizeMax: 514, Owner: f.short.Owner, Tags: f.short.Tags,
	}}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := images.ExtractImages(pages)
	require.NoError(t, err)
	assert.Equal(t, []images.Image{*known}, listed)
	for _, image := range []images.Image{f.short, f.long, f.empty, f.staged} {
		current, err := images.Get(t.Context(), f.owner, image.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &image, current)
	}
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L574-L578
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1855-L1871
func TestGlanceSizeFiltersDistinguishKnownFromUnknownAndUseLastBounds(t *testing.T) {
	f := createImageSizeFixtures(t)
	type imagePage struct {
		Images []images.Image `json:"images"`
		First  string         `json:"first"`
		Next   string         `json:"next"`
		Schema string         `json:"schema"`
	}
	read := func(t *testing.T, token string, query url.Values) imagePage {
		t.Helper()
		status, headers, body := request(t, f.instance, http.MethodGet, imagesPath+"?"+query.Encode(), "",
			map[string]string{"X-Auth-Token": token})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page imagePage
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Images)
		assert.Equal(t, "/v2/schemas/images", page.Schema)
		return page
	}
	known := []images.Image{f.short, f.long, f.empty, f.staged}
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []images.Image
	}{
		{"known minimum", url.Values{"size_min": {"512"}, "size_max": {"512"}}, f.primaryToken, []images.Image{f.empty}},
		{"negative min excludes unknown", url.Values{"size_min": {"-1"}}, f.primaryToken, known},
		{"negative max", url.Values{"size_max": {"-1"}}, f.primaryToken, []images.Image{}},
		{"reversed bounds", url.Values{"size_min": {"519"}, "size_max": {"515"}}, f.primaryToken, []images.Image{}},
		{"secondary shared known minimum", url.Values{"size_max": {"512"}}, f.secondaryToken, []images.Image{f.empty}},
		{
			"secondary explicit community", url.Values{"size_min": {"513"}, "size_max": {"519"}, "visibility": {"all"}},
			f.secondaryToken, []images.Image{f.long},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.query["tag"] = f.short.Tags
			test.query.Set("owner", f.short.Owner)
			page := read(t, test.token, test.query)
			assert.ElementsMatch(t, test.want, page.Images)
		})
	}
	for _, literal := range []string{"515", "+0515", " \t515\n", "5_15", "٥١٥"} {
		page := read(t, f.primaryToken, url.Values{
			"size_min": {literal}, "size_max": {"515"}, "owner": {f.short.Owner}, "tag": f.short.Tags,
		})
		assert.Equal(t, []images.Image{f.short}, page.Images)
	}
	for _, field := range []string{"size_min", "size_max"} {
		for _, invalid := range []string{"", "abc", "3.0", "0x3", "eq:3"} {
			query := url.Values{field: {invalid, "515"}, "tag": f.short.Tags, "owner": {f.short.Owner}}
			page := read(t, f.primaryToken, query)
			want := []images.Image{f.short, f.long, f.staged}
			if field == "size_max" {
				want = []images.Image{f.empty, f.short}
			}
			assert.ElementsMatch(t, want, page.Images)
			for _, values := range [][]string{{invalid}, {"515", invalid}} {
				status, _, body := request(t, f.instance, http.MethodGet,
					imagesPath+"?"+url.Values{field: values}.Encode(), "", map[string]string{"X-Auth-Token": f.primaryToken})
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
				assert.Equal(t, "Unable to filter on a range with a non-numeric value.", glanceErrorMessage(t, body))
			}
		}
	}
	query := url.Values{
		"size_min": {"abc", "+0515"}, "size_max": {"", " 5_19 "},
		"owner": {f.short.Owner}, "container_format": {"bare"}, "disk_format": {"qcow2"},
		"tag": f.short.Tags, "limit": {"1"},
	}
	canonical, err := url.ParseQuery(query.Encode())
	require.NoError(t, err)
	canonical.Set("size_min", "+0515")
	canonical.Set("size_max", " 5_19 ")
	checkLink := func(href, path string, expected url.Values) *url.URL {
		t.Helper()
		parsed, err := url.Parse(href)
		require.NoError(t, err)
		assert.Empty(t, parsed.Scheme)
		assert.Empty(t, parsed.Host)
		assert.Equal(t, path, parsed.Path)
		assert.Equal(t, glanceLinkQuery(expected), parsed.Query())
		return parsed
	}
	matched := []images.Image{}
	terminal := false
	for range 4 {
		page := read(t, f.primaryToken, query)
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
		next := checkLink(page.Next, "/v2/images", expected)
		query = next.Query()
	}
	assert.True(t, terminal)
	assert.ElementsMatch(t, []images.Image{f.short, f.staged, f.long}, matched)
	for _, projection := range []struct {
		image        images.Image
		size         string
		checksumNull bool
	}{
		{f.short, "515", false}, {f.empty, "512", false}, {f.staged, "517", true}, {f.unknown, "null", true},
	} {
		status, headers, body := request(t, f.instance, http.MethodGet, imagesPath+"/"+projection.image.ID, "",
			map[string]string{"X-Auth-Token": f.primaryToken})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var fields map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &fields))
		require.Contains(t, fields, "size")
		require.Contains(t, fields, "checksum")
		assert.JSONEq(t, projection.size, string(fields["size"]))
		if projection.checksumNull {
			assert.JSONEq(t, "null", string(fields["checksum"]))
		} else {
			var checksum string
			require.NoError(t, json.Unmarshal(fields["checksum"], &checksum))
			assert.NotEmpty(t, checksum)
		}
	}
}

type imageSizeFixtures struct {
	instance                                     *httptest.Server
	owner, consumer                              *gophercloud.ServiceClient
	primaryToken, secondaryToken                 string
	short, long, empty, staged, unknown, foreign images.Image
}

func createImageSizeFixtures(t *testing.T) imageSizeFixtures {
	t.Helper()
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	clients := imageClients(t, provider, second)
	create := func(client *gophercloud.ServiceClient, name string, visibility images.ImageVisibility) images.Image {
		t.Helper()
		image, err := images.Create(t.Context(), client, images.CreateOpts{
			Name: name, Visibility: &visibility, ContainerFormat: "bare", DiskFormat: "qcow2",
		}).Extract()
		require.NoError(t, err)
		tagged, err := images.Update(t.Context(), client, image.ID, images.UpdateOpts{
			images.ReplaceImageTags{NewTags: []string{"image filter", "size%2F+"}},
		}).Extract()
		require.NoError(t, err)
		return *tagged
	}
	f := imageSizeFixtures{
		instance: instance, owner: clients[0], consumer: clients[1], primaryToken: provider.Token(), secondaryToken: second.Token(),
		short:   create(clients[0], "size short", images.ImageVisibilityPrivate),
		long:    create(clients[0], "size long community", images.ImageVisibilityCommunity),
		empty:   create(clients[0], "size empty shared", images.ImageVisibilityShared),
		staged:  create(clients[0], "size staged", images.ImageVisibilityPrivate),
		unknown: create(clients[0], "size unknown", images.ImageVisibilityPrivate),
		foreign: create(clients[1], "foreign size short", images.ImageVisibilityPrivate),
	}
	for _, upload := range []struct {
		client   *gophercloud.ServiceClient
		id, data string
	}{
		{f.owner, f.short.ID, qcow2Text("abc")}, {f.owner, f.long.ID, qcow2Text("1234567")},
		{f.owner, f.empty.ID, qcow2Text("")}, {f.consumer, f.foreign.ID, qcow2Text("xyz")},
	} {
		require.NoError(t, imagedata.Upload(t.Context(), upload.client, upload.id, strings.NewReader(upload.data)).ExtractErr())
	}
	require.NoError(t, imagedata.Stage(t.Context(), f.owner, f.staged.ID, strings.NewReader(qcow2Text("stage"))).ExtractErr())
	_, err := members.Create(t.Context(), f.owner, f.empty.ID, f.foreign.Owner).Extract()
	require.NoError(t, err)
	_, err = members.Update(t.Context(), f.consumer, f.empty.ID, f.foreign.Owner, members.UpdateOpts{Status: "accepted"}).Extract()
	require.NoError(t, err)
	for _, item := range []struct {
		client *gophercloud.ServiceClient
		image  *images.Image
	}{
		{f.owner, &f.short}, {f.owner, &f.long}, {f.owner, &f.empty},
		{f.owner, &f.staged}, {f.owner, &f.unknown}, {f.consumer, &f.foreign},
	} {
		image, err := images.Get(t.Context(), item.client, item.image.ID).Extract()
		require.NoError(t, err)
		*item.image = *image
	}
	assert.Equal(t, int64(512), f.empty.SizeBytes)
	assert.NotEmpty(t, f.empty.Checksum)
	assert.Equal(t, int64(517), f.staged.SizeBytes)
	assert.Empty(t, f.staged.Checksum)
	assert.Equal(t, images.ImageStatusUploading, f.staged.Status)
	assert.Equal(t, images.ImageStatusQueued, f.unknown.Status)
	return f
}
