package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/members"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudGlanceImageDataRefusals(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	consumerProvider := authenticateSecond(t, instance)
	clients := imageClients(t, authenticate(t, instance), consumerProvider)
	owner, consumer := clients[0], clients[1]
	ctx := t.Context()
	created, err := images.Create(ctx, owner, images.CreateOpts{
		Name: "shared data", DiskFormat: "raw", ContainerFormat: "bare",
	}).Extract()
	require.NoError(t, err)
	_, err = members.Create(ctx, owner, created.ID, routerProjectID(t, consumerProvider)).Extract()
	require.NoError(t, err)

	foreignUpload := imagedata.Upload(ctx, consumer, created.ID, strings.NewReader("data")).ExtractErr()
	foreignStage := imagedata.Stage(ctx, consumer, created.ID, strings.NewReader("data")).ExtractErr()
	require.NoError(t, imagedata.Upload(ctx, owner, created.ID, strings.NewReader("data")).ExtractErr())
	secondUpload := imagedata.Upload(ctx, owner, created.ID, strings.NewReader("other")).ExtractErr()
	lateStage := imagedata.Stage(ctx, owner, created.ID, strings.NewReader("other")).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(foreignUpload, http.StatusForbidden), "%v", foreignUpload)
	assert.True(t, gophercloud.ResponseCodeIs(foreignStage, http.StatusForbidden), "%v", foreignStage)
	assert.True(t, gophercloud.ResponseCodeIs(secondUpload, http.StatusConflict), "%v", secondUpload)
	assert.True(t, gophercloud.ResponseCodeIs(lateStage, http.StatusConflict), "%v", lateStage)
}

func TestGophercloudGlanceMembershipOutlivesVisibilityChanges(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	consumerProvider := authenticateSecond(t, instance)
	clients := imageClients(t, authenticate(t, instance), consumerProvider)
	owner, consumer := clients[0], clients[1]
	consumerID := routerProjectID(t, consumerProvider)
	ctx := t.Context()
	created, err := images.Create(ctx, owner, images.CreateOpts{Name: "shared members"}).Extract()
	require.NoError(t, err)
	for _, member := range []string{consumerID, "another-project"} {
		_, err = members.Create(ctx, owner, created.ID, member).Extract()
		require.NoError(t, err)
	}
	memberIDs := func() []string {
		pages, err := members.List(consumer, created.ID).AllPages(ctx)
		require.NoError(t, err)
		listed, err := members.ExtractMembers(pages)
		require.NoError(t, err)
		ids := []string{}
		for _, member := range listed {
			ids = append(ids, member.MemberID)
		}
		return ids
	}
	setVisibility := func(visibility images.ImageVisibility) {
		_, err := images.Update(ctx, owner, created.ID, images.UpdateOpts{
			images.UpdateVisibility{Visibility: visibility},
		}).Extract()
		require.NoError(t, err)
	}

	own := memberIDs()
	_, otherErr := members.Get(ctx, consumer, created.ID, "another-project").Extract()
	_, err = members.Update(ctx, consumer, created.ID, consumerID, members.UpdateOpts{Status: "rejected"}).Extract()
	require.NoError(t, err)
	_, rejectedErr := images.Get(ctx, consumer, created.ID).Extract()
	listedRejected := listedImageIDs(t, consumer, images.ListOpts{})
	setVisibility(images.ImageVisibilityPrivate)
	_, privateErr := images.Get(ctx, consumer, created.ID).Extract()
	setVisibility(images.ImageVisibilityShared)
	kept, err := members.Get(ctx, consumer, created.ID, consumerID).Extract()
	require.NoError(t, err)
	require.NoError(t, images.Delete(ctx, owner, created.ID).ExtractErr())
	_, deletedErr := members.Get(ctx, owner, created.ID, consumerID).Extract()

	assert.Equal(t, []string{consumerID}, own)
	assert.True(t, gophercloud.ResponseCodeIs(otherErr, http.StatusNotFound), "%v", otherErr)
	assert.NoError(t, rejectedErr)
	assert.NotContains(t, listedRejected, created.ID)
	assert.True(t, gophercloud.ResponseCodeIs(privateErr, http.StatusNotFound), "%v", privateErr)
	assert.Equal(t, "rejected", kept.Status)
	assert.True(t, gophercloud.ResponseCodeIs(deletedErr, http.StatusNotFound), "%v", deletedErr)
}
