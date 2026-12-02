package image_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L588-L628
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L697-L713
func TestImageOwnerFilterNarrowsVisiblePublicAndPrivateImages(t *testing.T) {
	fixture := newVisibilityFixture(t)
	service := fixture.service

	strangerSelectsPublicOwner := service.List(memberStranger, app.ListFilter{
		Owner: pointer(memberOwner),
	})
	consumerSelectsOwnImages := service.List(memberConsumer, app.ListFilter{
		Owner: pointer(memberConsumer),
	})
	consumerSelectsPublicOwner := service.List(memberConsumer, app.ListFilter{
		Owner: pointer(memberOwner),
	})
	strangerSelectsForeignPrivate := service.List(memberStranger, app.ListFilter{
		Owner: pointer(memberOwner), Visibility: pointer(domain.VisibilityPrivate),
	})

	assert.Equal(t, []domain.Image{fixture.public}, strangerSelectsPublicOwner)
	assert.Equal(t, []domain.Image{fixture.foreign}, consumerSelectsOwnImages)
	assert.Equal(t, []domain.Image{fixture.accepted, fixture.public}, consumerSelectsPublicOwner)
	assert.Empty(t, strangerSelectsForeignPrivate)
}
