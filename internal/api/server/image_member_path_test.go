package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/members"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_members.py#L125-L344
func TestGophercloudSharesImageWithEscapedMemberPaths(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	ownerProvider, consumerProvider := authenticate(t, instance), authenticateSecond(t, instance)
	clients, ctx := imageClients(t, ownerProvider, consumerProvider), t.Context()
	owner, consumer := clients[0], clients[1]
	consumerID := tokenProjectID(t, consumerProvider)
	shared := images.ImageVisibilityShared
	image, err := images.Create(ctx, owner, images.CreateOpts{Name: "encoded membership", Visibility: &shared}).Extract()
	require.NoError(t, err)
	baseline, err := images.Get(ctx, owner, image.ID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+image.ID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	escapedImage := strings.Replace(image.ID, "-", "%2D", 1)
	escapedMember := fmt.Sprintf("%%%02X%s", consumerID[0], consumerID[1:])

	added, err := members.Create(ctx, owner, escapedImage, consumerID).Extract()

	require.NoError(t, err)
	assert.Equal(t, image.ID, added.ImageID)
	assert.Equal(t, consumerID, added.MemberID)
	assert.Equal(t, "pending", added.Status)
	pages, err := members.List(owner, escapedImage).AllPages(ctx)
	require.NoError(t, err)
	listed, err := members.ExtractMembers(pages)
	require.NoError(t, err)
	assert.Equal(t, []members.Member{*added}, listed)
	read, err := members.Get(ctx, owner, escapedImage, escapedMember).Extract()
	require.NoError(t, err)
	assert.Equal(t, added, read)
	assert.NotContains(t, listedImageIDs(t, consumer, images.ListOpts{}), image.ID)
	accepted, err := members.Update(ctx, consumer, escapedImage, escapedMember, members.UpdateOpts{Status: "accepted"}).Extract()
	require.NoError(t, err)
	want := *added
	want.Status, want.UpdatedAt = "accepted", accepted.UpdatedAt
	assert.False(t, accepted.UpdatedAt.Before(added.UpdatedAt))
	assert.Equal(t, &want, accepted)
	assert.Contains(t, listedImageIDs(t, consumer, images.ListOpts{}), image.ID)
	require.NoError(t, members.Delete(ctx, owner, escapedImage, escapedMember).ExtractErr())
	_, err = images.Get(ctx, consumer, image.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	pages, err = members.List(owner, image.ID).AllPages(ctx)
	require.NoError(t, err)
	listed, err = members.ExtractMembers(pages)
	require.NoError(t, err)
	assert.Empty(t, listed)
	_, err = images.Get(ctx, owner, image.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(ctx, owner, image.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, recovered)
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_members.py#L125-L344
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_members.py#L396-L435
func TestGlanceMemberRoutesDecodeEachIDOnce(t *testing.T) {
	for _, operation := range []struct {
		name, method string
		child        bool
	}{
		{"list parent", http.MethodGet, false},
		{"create parent", http.MethodPost, false},
		{"get parent", http.MethodGet, false},
		{"get child", http.MethodGet, true},
		{"update parent", http.MethodPut, false},
		{"update child", http.MethodPut, true},
		{"delete parent", http.MethodDelete, false},
		{"delete child", http.MethodDelete, true},
	} {
		t.Run(operation.name, func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			ownerProvider, consumerProvider := authenticate(t, instance), authenticateSecond(t, instance)
			clients, ctx := imageClients(t, ownerProvider, consumerProvider), t.Context()
			consumerID := tokenProjectID(t, consumerProvider)
			shared := images.ImageVisibilityShared
			image, err := images.Create(ctx, clients[0], images.CreateOpts{Name: "wire member paths", Visibility: &shared}).Extract()
			require.NoError(t, err)
			baseline, err := members.Create(ctx, clients[0], image.ID, consumerID).Extract()
			require.NoError(t, err)
			imageID, memberID := strings.Replace(image.ID, "-", "%2D", 1), consumerID
			if operation.child {
				imageID, memberID = image.ID, fmt.Sprintf("%%%02X%s", consumerID[0], consumerID[1:])
			}
			path := imagesPath + "/" + imageID + "/members"
			canonical := imagesPath + "/" + image.ID + "/members"
			collection := strings.HasPrefix(operation.name, "list") || strings.HasPrefix(operation.name, "create")
			if !collection {
				path += "/" + memberID
				canonical += "/" + consumerID
			}
			token, payload := ownerProvider.Token(), ""
			if operation.method == http.MethodPut {
				token, payload = consumerProvider.Token(), `{"status":"accepted"}`
			}
			if operation.method == http.MethodPost {
				payload = `{"member":"literal%2F-member"}`
			}
			unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
			for _, denied := range []struct {
				token  string
				status int
			}{
				{"", http.StatusUnauthorized}, {"invalid-token", http.StatusUnauthorized},
				{unscoped.Token(), http.StatusForbidden},
			} {
				status, headers, body := request(t, instance, operation.method, path, payload,
					map[string]string{"X-Auth-Token": denied.token})
				require.Equal(t, denied.status, status, "%s", body)
				if denied.status == http.StatusUnauthorized {
					assert.Equal(t, "Keystone", headers.Get("WWW-Authenticate"))
				}
			}
			doubled := strings.Replace(path, "%", "%25", 1)
			status, _, body := request(t, instance, operation.method, doubled, payload,
				map[string]string{"X-Auth-Token": token})
			require.Equal(t, http.StatusNotFound, status, "%s", body)
			if operation.method == http.MethodPut {
				status, _, body := request(t, instance, operation.method, canonical, `{"status":"accept%65d"}`,
					map[string]string{"X-Auth-Token": token})
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
			}
			if operation.method == http.MethodPost || operation.method == http.MethodDelete || operation.method == http.MethodPut {
				forbidden := consumerProvider.Token()
				if operation.method == http.MethodPut {
					forbidden = ownerProvider.Token()
				}
				status, _, body := request(t, instance, operation.method, path, payload,
					map[string]string{"X-Auth-Token": forbidden})
				require.Equal(t, http.StatusForbidden, status, "%s", body)
			}

			status, headers, body := request(t, instance, operation.method, path, payload,
				map[string]string{"X-Auth-Token": token})

			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			if operation.method == http.MethodDelete {
				require.Equal(t, http.StatusNoContent, status, "%s", body)
				assert.Empty(t, body)
				_, err := members.Get(ctx, clients[0], image.ID, consumerID).Extract()
				assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
				return
			}
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			if strings.HasPrefix(operation.name, "list") {
				var listed struct {
					Members []json.RawMessage `json:"members"`
					Schema  string            `json:"schema"`
				}
				require.NoError(t, json.Unmarshal(body, &listed))
				assert.Equal(t, memberListSchemaPath, listed.Schema)
				require.Len(t, listed.Members, 1)
				body = listed.Members[0]
			}
			var shown map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(body, &shown))
			assert.Len(t, shown, 6)
			assert.JSONEq(t, fmt.Sprintf("%q", image.ID), string(shown["image_id"]))
			assert.JSONEq(t, fmt.Sprintf("%q", memberSchemaPath), string(shown["schema"]))
			wantID, wantStatus := consumerID, "pending"
			if operation.method == http.MethodPost {
				wantID = "literal%2F-member"
			}
			if operation.method == http.MethodPut {
				wantStatus = "accepted"
			}
			assert.JSONEq(t, fmt.Sprintf("%q", wantID), string(shown["member_id"]))
			assert.JSONEq(t, fmt.Sprintf("%q", wantStatus), string(shown["status"]))
			current, err := members.Get(ctx, clients[0], image.ID, url.PathEscape(wantID)).Extract()
			require.NoError(t, err)
			assert.JSONEq(t, fmt.Sprintf("%q", current.CreatedAt.Format(memberTimestampLayout)), string(shown["created_at"]))
			assert.JSONEq(t, fmt.Sprintf("%q", current.UpdatedAt.Format(memberTimestampLayout)), string(shown["updated_at"]))
			if operation.method != http.MethodPost {
				assert.Equal(t, baseline.CreatedAt, current.CreatedAt)
			}
		})
	}
}

func TestGlanceMemberBodyAndPathKeepLiteralPercentEscapes(t *testing.T) {
	instance := startServer(t, "")
	client, ctx := imageClients(t, authenticate(t, instance))[0], t.Context()
	shared := images.ImageVisibilityShared
	image, err := images.Create(ctx, client, images.CreateOpts{Name: "literal member", Visibility: &shared}).Extract()
	require.NoError(t, err)
	created, err := members.Create(ctx, client, image.ID, "member%2F").Extract()
	require.NoError(t, err)
	assert.Equal(t, "member%2F", created.MemberID)
	read, err := members.Get(ctx, client, image.ID, "member%252F").Extract()
	require.NoError(t, err)
	assert.Equal(t, created, read)
	_, err = members.Get(ctx, client, image.ID, "member%2F").Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	require.NoError(t, members.Delete(ctx, client, image.ID, "member%252F").ExtractErr())
	_, err = members.Get(ctx, client, image.ID, "member%252F").Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}
