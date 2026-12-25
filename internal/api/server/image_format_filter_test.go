package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/members"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L521-L568
func TestGophercloudSelectsBootImageFormatsWithoutConsumingMetadataFailure(t *testing.T) {
	f := createImageFormatFixtures(t)
	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/image/images/"+f.qcow2.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, test := range []struct {
		name   string
		client *gophercloud.ServiceClient
		opts   images.ListOpts
		want   []images.Image
	}{
		{
			"bare excludes unset", f.owner,
			images.ListOpts{ContainerFormat: "bare", Owner: f.qcow2.Owner, Tags: f.qcow2.Tags},
			[]images.Image{f.qcow2, f.community, f.raw},
		},
		{
			"qcow2", f.owner, images.ListOpts{DiskFormat: "qcow2", Tags: f.qcow2.Tags},
			[]images.Image{f.qcow2, f.community},
		},
		{
			"raw boot selection", f.owner, images.ListOpts{
				ContainerFormat: "eq:bare", DiskFormat: "eq:raw", Owner: f.raw.Owner,
				Tags: f.raw.Tags, Status: images.ImageStatusActive,
			}, []images.Image{f.raw},
		},
		{
			"quoted membership across pages", f.owner, images.ListOpts{
				ContainerFormat: `in:"bare"`, DiskFormat: `in:"qcow2",raw`, Owner: f.qcow2.Owner,
				Tags: f.qcow2.Tags, Limit: 1,
			}, []images.Image{f.qcow2, f.community, f.raw},
		},
		{
			"private conjunction", f.owner, images.ListOpts{
				ContainerFormat: "bare", DiskFormat: "qcow2", Visibility: images.ImageVisibilityPrivate,
				Name: f.qcow2.Name, Tags: f.qcow2.Tags,
			}, []images.Image{f.qcow2},
		},
		{
			"foreign default visibility", f.consumer,
			images.ListOpts{ContainerFormat: "bare", DiskFormat: "in:qcow2,raw", Owner: f.qcow2.Owner},
			[]images.Image{f.raw},
		},
		{
			"foreign explicit community", f.consumer, images.ListOpts{
				DiskFormat: "qcow2", Owner: f.qcow2.Owner, Visibility: images.ImageVisibilityCommunity,
			}, []images.Image{f.community},
		},
		{
			"foreign private not exposed", f.owner,
			images.ListOpts{ContainerFormat: "bare", DiskFormat: "qcow2", Owner: f.foreign.Owner}, []images.Image{},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			pages, err := images.List(test.client, test.opts).AllPages(t.Context())
			require.NoError(t, err)
			listed, err := images.ExtractImages(pages)
			require.NoError(t, err)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	_, err := images.Get(t.Context(), f.owner, f.qcow2.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(t.Context(), f.owner, f.qcow2.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.qcow2, recovered)
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/utils.py#L779-L822
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1855-L1875
func TestGlanceFormatFiltersParseLastOperandsAndPreserveCanonicalPageQueries(t *testing.T) {
	f := createImageFormatFixtures(t)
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
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []images.Image
	}{
		{
			"quoted membership", url.Values{"container_format": {`in:"bare"`}, "disk_format": {`in:"qcow2",raw`}},
			f.primaryToken, []images.Image{f.qcow2, f.community, f.raw},
		},
		{
			"space after comma is literal", url.Values{"disk_format": {"in:raw, qcow2"}},
			f.primaryToken, []images.Image{f.raw},
		},
		{"quoted comma is literal", url.Values{"disk_format": {`in:"raw,qcow2"`}}, f.primaryToken, []images.Image{}},
		{
			"foreign default visibility", url.Values{"container_format": {"bare"}, "disk_format": {"in:raw,qcow2"}},
			f.secondaryToken, []images.Image{f.raw},
		},
		{
			"foreign explicit visibility", url.Values{"disk_format": {"in:raw,qcow2"}, "visibility": {"all"}},
			f.secondaryToken, []images.Image{f.community, f.raw},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.query["tag"] = f.qcow2.Tags
			test.query.Set("owner", f.qcow2.Owner)
			page := read(t, test.token, imagesPath+"?"+test.query.Encode())
			assert.ElementsMatch(t, test.want, page.Images)
		})
	}
	for _, field := range []string{"container_format", "disk_format"} {
		for _, value := range []string{"", "eq:", `in:""`, "in:", "unknown-format", "eq:unknown-format", "raw,qcow2"} {
			page := read(t, f.primaryToken, imagesPath+"?"+url.Values{field: {value}, "tag": f.qcow2.Tags}.Encode())
			assert.Empty(t, page.Images, "%s=%q", field, value)
		}
		valid := "bare"
		want := []images.Image{f.qcow2, f.community, f.raw}
		if field == "disk_format" {
			valid, want = "qcow2", []images.Image{f.qcow2, f.community}
		}
		page := read(t, f.primaryToken, imagesPath+"?"+url.Values{
			field: {"unsupported:bad", valid}, "tag": f.qcow2.Tags,
		}.Encode())
		assert.ElementsMatch(t, want, page.Images)
		for _, invalid := range []struct{ value, message string }{
			{"unsupported:bad", "Unable to filter by unknown operator 'unsupported'."},
			{`in:raw"qcow2"`, `Invalid filter value raw"qcow2". There is no comma before opening quotation mark.`},
			{`in:"raw"x`, `Invalid filter value "raw"x. There is no comma after closing quotation mark.`},
			{`in:"raw`, `Invalid filter value "raw. The quote is not closed.`},
		} {
			for _, values := range [][]string{{invalid.value}, {valid, invalid.value}} {
				status, _, body := request(t, f.instance, http.MethodGet,
					imagesPath+"?"+url.Values{field: values}.Encode(), "", map[string]string{"X-Auth-Token": f.primaryToken})
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
				assert.Equal(t, invalid.message, glanceErrorMessage(t, body))
			}
		}
	}
	query := url.Values{
		"container_format": {"unsupported:bad", "eq:bare"},
		"disk_format":      {`in:"`, `in:"qcow2",raw`}, "owner": {f.foreign.Owner, f.qcow2.Owner},
		"tag": f.qcow2.Tags, "limit": {"1"},
	}
	canonical, err := url.ParseQuery(query.Encode())
	require.NoError(t, err)
	for _, field := range []string{"container_format", "disk_format", "owner"} {
		values := query[field]
		canonical.Set(field, values[len(values)-1])
	}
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
	assert.ElementsMatch(t, []images.Image{f.qcow2, f.community, f.raw}, matched)
	status, headers, body := request(t, f.instance, http.MethodGet, imagesPath+"/"+f.unset.ID, "",
		map[string]string{"X-Auth-Token": f.primaryToken})
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	var unset map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &unset))
	for _, field := range []string{"container_format", "disk_format"} {
		require.Contains(t, unset, field)
		assert.JSONEq(t, "null", string(unset[field]))
	}
}

type imageFormatFixtures struct {
	instance                              *httptest.Server
	owner, consumer                       *gophercloud.ServiceClient
	primaryToken, secondaryToken          string
	qcow2, community, raw, unset, foreign images.Image
}

func createImageFormatFixtures(t *testing.T) imageFormatFixtures {
	t.Helper()
	instance := startServerWithSecondFixture(t, "")
	ownFixtureImage(t, instance)
	hideFixtureImage(t, instance)
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	clients := imageClients(t, provider, second)
	tag := func(client *gophercloud.ServiceClient, imageID string) images.Image {
		t.Helper()
		image, err := images.Update(t.Context(), client, imageID, images.UpdateOpts{
			images.ReplaceImageTags{NewTags: []string{"boot image", "format%2F+"}},
		}).Extract()
		require.NoError(t, err)
		return *image
	}
	create := func(client *gophercloud.ServiceClient, name string, visibility images.ImageVisibility, formatted bool) images.Image {
		t.Helper()
		opts := images.CreateOpts{Name: name, Visibility: &visibility}
		if formatted {
			opts.ContainerFormat, opts.DiskFormat = "bare", "qcow2"
		}
		image, err := images.Create(t.Context(), client, opts).Extract()
		require.NoError(t, err)
		return tag(client, image.ID)
	}
	f := imageFormatFixtures{
		instance: instance, owner: clients[0], consumer: clients[1], primaryToken: provider.Token(), secondaryToken: second.Token(),
		qcow2:     create(clients[0], "boot qcow2", images.ImageVisibilityPrivate, true),
		community: create(clients[0], "boot community", images.ImageVisibilityCommunity, true),
		unset:     create(clients[0], "formats unset", images.ImageVisibilityPrivate, false),
		foreign:   create(clients[1], "foreign boot", images.ImageVisibilityPrivate, true),
	}
	storage, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	uploaded, err := volumes.UploadImage(t.Context(), storage, fixtureVolumeID, volumes.UploadImageOpts{
		ImageName: "boot raw", ContainerFormat: "bare", DiskFormat: "raw",
	}).Extract()
	require.NoError(t, err)
	f.raw = tag(f.owner, uploaded.ImageID)
	assert.Equal(t, "bare", f.raw.ContainerFormat)
	assert.Equal(t, "raw", f.raw.DiskFormat)
	assert.Equal(t, images.ImageStatusActive, f.raw.Status)
	assert.Equal(t, f.qcow2.Owner, f.raw.Owner)
	_, err = members.Create(t.Context(), f.owner, f.raw.ID, f.foreign.Owner).Extract()
	require.NoError(t, err)
	_, err = members.Update(t.Context(), f.consumer, f.raw.ID, f.foreign.Owner, members.UpdateOpts{Status: "accepted"}).Extract()
	require.NoError(t, err)
	return f
}
