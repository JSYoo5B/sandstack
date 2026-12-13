package server_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/members"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/tasks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type replaceImageOwner struct {
	NewOwner string
}

func (r replaceImageOwner) ToImagePatchMap() map[string]any {
	return map[string]any{"op": "replace", "path": "/owner", "value": r.NewOwner}
}

func adminImageClient(t *testing.T, instance *httptest.Server) *gophercloud.ServiceClient {
	t.Helper()
	provider := &gophercloud.ProviderClient{HTTPClient: *http.DefaultClient}
	provider.SetToken(issueAdminToken(t, instance, "").ID)
	return &gophercloud.ServiceClient{
		ProviderClient: provider,
		Endpoint:       instance.URL + imagePath + "/",
		ResourceBase:   instance.URL + imagePath + "/v2/",
		Type:           "image",
	}
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/image/v2/images/requests.go
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L833-L861
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/tasks.py#L22-L42
func TestGophercloudAdministratorReplacesImageOwner(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	ctx := t.Context()
	endpoint := gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic}
	ownerClient, err := openstack.NewImageV2(authenticate(t, instance), endpoint)
	require.NoError(t, err)
	second := authenticateSecond(t, instance)
	secondClient, err := openstack.NewImageV2(second, endpoint)
	require.NoError(t, err)
	admin := adminImageClient(t, instance)
	visibility := images.ImageVisibilityShared
	created, err := images.Create(ctx, ownerClient, images.CreateOpts{Name: "transfer", Visibility: &visibility}).Extract()
	require.NoError(t, err)
	_, err = members.Create(ctx, ownerClient, created.ID, "consumer").Extract()
	require.NoError(t, err)
	secondProject := tokenProjectID(t, second)

	_, refused := images.Update(ctx, ownerClient, created.ID, images.UpdateOpts{
		replaceImageOwner{NewOwner: secondProject},
	}).Extract()
	updated, err := images.Update(ctx, admin, created.ID, images.UpdateOpts{
		replaceImageOwner{NewOwner: secondProject},
	}).Extract()
	require.NoError(t, err)
	shown, showErr := images.Get(ctx, secondClient, created.ID).Extract()
	memberPages, memberErr := members.List(secondClient, created.ID).AllPages(ctx)
	_, formerErr := images.Get(ctx, ownerClient, created.ID).Extract()
	_, tasksErr := tasks.List(admin, tasks.ListOpts{Limit: 1}).AllPages(ctx)

	assert.True(t, gophercloud.ResponseCodeIs(refused, http.StatusForbidden), "%v", refused)
	assert.ErrorContains(t, refused, "Owner can't be updated by non admin.")
	assert.Equal(t, secondProject, updated.Owner)
	require.NoError(t, showErr)
	assert.Equal(t, secondProject, shown.Owner)
	require.NoError(t, memberErr)
	shared, err := members.ExtractMembers(memberPages)
	require.NoError(t, err)
	require.Len(t, shared, 1)
	assert.Equal(t, "consumer", shared[0].MemberID)
	assert.True(t, gophercloud.ResponseCodeIs(formerErr, http.StatusNotFound), "%v", formerErr)
	assert.True(t, gophercloud.ResponseCodeIs(tasksErr, http.StatusGone), "%v", tasksErr)
	assert.ErrorContains(t, tasksErr, tasksGoneMessage)
}
