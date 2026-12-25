package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/members"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L521-L572
func TestGophercloudFiltersImageOwnersWithinVisibilityAndMembership(t *testing.T) {
	f := createImageOwnerFixtures(t)
	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/image/images/"+f.private.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	list := func(t *testing.T, client *gophercloud.ServiceClient, opts images.ListOpts, want []images.Image) {
		t.Helper()
		pages, err := images.List(client, opts).AllPages(t.Context())
		require.NoError(t, err)
		listed, err := images.ExtractImages(pages)
		require.NoError(t, err)
		assert.ElementsMatch(t, want, listed)
	}
	for _, test := range []struct {
		name   string
		client *gophercloud.ServiceClient
		opts   images.ListOpts
		want   []images.Image
	}{
		{
			"own images", f.owner, images.ListOpts{Owner: f.private.Owner},
			[]images.Image{f.fixture, f.private, f.community, f.shared},
		},
		{"secondary own private", f.consumer, images.ListOpts{Owner: f.consumerPrivate.Owner}, []images.Image{f.consumerPrivate}},
		{"foreign private stays hidden", f.owner, images.ListOpts{Owner: f.consumerPrivate.Owner}, []images.Image{}},
		{"pending shared not listed by default", f.consumer, images.ListOpts{Owner: f.private.Owner}, []images.Image{}},
		{
			"pending membership selector", f.consumer,
			images.ListOpts{Owner: f.private.Owner, MemberStatus: images.ImageMemberStatus("pending")},
			[]images.Image{f.shared},
		},
		{
			"community explicitly visible", f.consumer,
			images.ListOpts{Owner: f.private.Owner, Visibility: images.ImageVisibility("all")},
			[]images.Image{f.community},
		},
		{
			"other selectors AND across pages", f.owner, images.ListOpts{
				Owner: f.private.Owner, Name: f.private.Name, Status: images.ImageStatusQueued,
				Visibility: images.ImageVisibilityPrivate, Tags: f.private.Tags, Limit: 1,
			}, []images.Image{f.private},
		},
	} {
		t.Run(test.name, func(t *testing.T) { list(t, test.client, test.opts, test.want) })
	}
	_, err := members.Update(t.Context(), f.consumer, f.shared.ID, f.consumerPrivate.Owner,
		members.UpdateOpts{Status: "accepted"}).Extract()
	require.NoError(t, err)
	shared, err := images.Get(t.Context(), f.owner, f.shared.ID).Extract()
	require.NoError(t, err)
	t.Run("accepted shared now listed", func(t *testing.T) {
		list(t, f.consumer, images.ListOpts{Owner: f.private.Owner}, []images.Image{*shared})
	})
	_, err = images.Get(t.Context(), f.owner, f.private.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(t.Context(), f.owner, f.private.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.private, recovered)
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1855-L1875
// https://github.com/Pylons/webob/blob/ebf7054032ae2fb93c51c5fd3fc0adb24cc29af3/src/webob/multidict.py#L94-L98
func TestGlanceOwnerFiltersUseLastLiteralValueAndCanonicalPageQueries(t *testing.T) {
	f := createImageOwnerFixtures(t)
	_, err := members.Update(t.Context(), f.consumer, f.shared.ID, f.consumerPrivate.Owner,
		members.UpdateOpts{Status: "accepted"}).Extract()
	require.NoError(t, err)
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
	owned := []images.Image{f.fixture, f.private, f.community, f.shared}
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []images.Image
	}{
		{"last owner primary", url.Values{"owner": {f.consumerPrivate.Owner, f.private.Owner}}, f.primaryToken, owned},
		{"last owner foreign", url.Values{"owner": {f.private.Owner, f.consumerPrivate.Owner}}, f.primaryToken, []images.Image{}},
		{"last owner empty", url.Values{"owner": {f.private.Owner, ""}}, f.primaryToken, []images.Image{}},
		{"empty then owner", url.Values{"owner": {"", f.private.Owner}}, f.primaryToken, owned},
		{"accepted shared visible", url.Values{"owner": {f.private.Owner}}, f.secondaryToken, []images.Image{f.shared}},
		{
			"community explicit", url.Values{"owner": {f.private.Owner}, "visibility": {"community"}},
			f.secondaryToken, []images.Image{f.community},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			page := read(t, test.token, imagesPath+"?"+test.query.Encode())
			assert.ElementsMatch(t, test.want, page.Images)
			expected, err := url.ParseQuery(test.query.Encode())
			require.NoError(t, err)
			owners := test.query["owner"]
			expected.Set("owner", owners[len(owners)-1])
			first, err := url.Parse(page.First)
			require.NoError(t, err)
			assert.Equal(t, "/v2/images", first.Path)
			assert.Equal(t, expected, first.Query())
		})
	}
	for _, literal := range []string{
		"", "not-a-uuid", strings.Repeat("한", 256), "literal%2F+ owner",
		"eq:" + f.private.Owner, "in:" + f.private.Owner + "," + f.consumerPrivate.Owner,
		fmt.Sprintf("%%%02X%s", f.private.Owner[0], f.private.Owner[1:]),
	} {
		page := read(t, f.primaryToken, imagesPath+"?"+url.Values{"owner": {literal}}.Encode())
		assert.Empty(t, page.Images, "%q", literal)
	}
	query := url.Values{
		"owner": {f.consumerPrivate.Owner, f.private.Owner}, "status": {"queued"},
		"tag": f.private.Tags, "visibility": {"all"}, "limit": {"1"},
	}
	canonical, err := url.ParseQuery(query.Encode())
	require.NoError(t, err)
	canonical.Set("owner", f.private.Owner)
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
	assert.True(t, terminal, "Glance's final full page is followed by an empty terminal page")
	assert.ElementsMatch(t, []images.Image{f.private, f.community, f.shared}, matched)
	status, _, body := request(t, f.instance, http.MethodGet,
		imagesPath+"?"+url.Values{"owner": {f.consumerPrivate.Owner}, "marker": {f.private.ID}}.Encode(), "",
		map[string]string{"X-Auth-Token": f.secondaryToken})
	require.Equal(t, http.StatusForbidden, status, "%s", body)
}

type imageOwnerFixtures struct {
	instance                                             *httptest.Server
	owner, consumer                                      *gophercloud.ServiceClient
	primaryToken, secondaryToken                         string
	fixture, private, community, shared, consumerPrivate images.Image
}

func createImageOwnerFixtures(t *testing.T) imageOwnerFixtures {
	t.Helper()
	instance := startServerWithSecondFixture(t, "")
	ownFixtureImage(t, instance)
	hideFixtureImage(t, instance)
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	clients := imageClients(t, provider, second)
	create := func(client *gophercloud.ServiceClient, name string, visibility images.ImageVisibility) images.Image {
		t.Helper()
		image, err := images.Create(t.Context(), client, images.CreateOpts{
			Name: name, Visibility: &visibility,
		}).Extract()
		require.NoError(t, err)
		tagged, err := images.Update(t.Context(), client, image.ID, images.UpdateOpts{
			images.ReplaceImageTags{NewTags: []string{"owner%2F+", "page one"}},
		}).Extract()
		require.NoError(t, err)
		return *tagged
	}
	f := imageOwnerFixtures{
		instance: instance, owner: clients[0], consumer: clients[1], primaryToken: provider.Token(), secondaryToken: second.Token(),
		private:         create(clients[0], "owner private", images.ImageVisibilityPrivate),
		community:       create(clients[0], "owner community", images.ImageVisibilityCommunity),
		shared:          create(clients[0], "owner shared", images.ImageVisibilityShared),
		consumerPrivate: create(clients[1], "consumer private", images.ImageVisibilityPrivate),
	}
	fixture, err := images.Get(t.Context(), f.owner, fixtureImageID).Extract()
	require.NoError(t, err)
	assert.Equal(t, images.ImageVisibilityPrivate, fixture.Visibility)
	assert.Equal(t, f.private.Owner, fixture.Owner)
	f.fixture = *fixture
	_, err = members.Create(t.Context(), f.owner, f.shared.ID, f.consumerPrivate.Owner).Extract()
	require.NoError(t, err)
	return f
}
