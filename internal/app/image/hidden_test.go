package image_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L528-L534
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L482-L484
func TestHiddenImagesLeaveOnlyTheDefaultList(t *testing.T) {
	fixture := newVisibilityFixture(t)
	service := fixture.service
	hidden, err := service.Update(asMember(memberOwner), fixture.community.ID, app.ImageUpdate{Hidden: pointer(true)})
	require.NoError(t, err)
	require.True(t, hidden.Hidden)

	ownerDefault := listedNames(t, service, memberOwner, app.ListFilter{})
	ownerHidden := listedNames(t, service, memberOwner, app.ListFilter{Hidden: true})
	strangerHidden := listedNames(t, service, memberStranger, app.ListFilter{
		Hidden: true, Visibility: pointer(domain.VisibilityCommunity),
	})
	strangerVisible := listedNames(t, service, memberStranger, app.ListFilter{
		Visibility: pointer(domain.VisibilityCommunity),
	})
	read, readErr := service.Get(memberStranger, hidden.ID)

	assert.Equal(t, []string{"rejected", "pending", "accepted", "private", "public"}, ownerDefault)
	assert.Equal(t, []string{"community"}, ownerHidden)
	assert.Equal(t, []string{"community"}, strangerHidden)
	assert.Empty(t, strangerVisible)
	assert.NoError(t, readErr)
	assert.True(t, read.Hidden)
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1916-L1920
func TestImagesAreCreatedVisibleUnlessHidden(t *testing.T) {
	ids := []string{"00000001-0000-4000-8000-000000000000", "00000002-0000-4000-8000-000000000000"}
	service := app.New(sharedSeed(), time.Now, "", func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	})

	visible, visibleErr := service.Create(memberOwner, app.CreateOptions{Name: "visible"})
	hidden, hiddenErr := service.Create(memberOwner, app.CreateOptions{Name: "hidden", Hidden: true})

	require.NoError(t, visibleErr)
	require.NoError(t, hiddenErr)
	assert.False(t, visible.Hidden)
	assert.True(t, hidden.Hidden)
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/policies/base.py#L36-L74
func TestOnlyTheOwnerHidesAnImage(t *testing.T) {
	fixture := newVisibilityFixture(t)
	service := fixture.service

	_, consumerErr := service.Update(asMember(memberConsumer), fixture.accepted.ID, app.ImageUpdate{Hidden: pointer(true)})
	_, strangerErr := service.Update(asMember(memberStranger), fixture.private.ID, app.ImageUpdate{Hidden: pointer(true)})
	unchanged, getErr := service.Get(memberOwner, fixture.accepted.ID)

	assert.ErrorIs(t, consumerErr, app.ErrImageForbidden)
	assert.ErrorIs(t, strangerErr, app.ErrImageNotFound)
	require.NoError(t, getErr)
	assert.False(t, unchanged.Hidden)
	assert.Equal(t, fixture.accepted.UpdatedAt, unchanged.UpdatedAt)
}
