package image_test

import (
	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

func (s *imagePolicySuite) TestFetchLocationsRequiresServiceOrAdminRole() {
	member := asMember(memberOwner)

	_, memberErr := s.service.FetchLocations(member, s.private.ID)
	_, hiddenErr := s.service.FetchLocations(asMember(memberStranger), s.private.ID)
	_, missingErr := s.service.FetchLocations(caller(memberOwner, "service"), "missing")

	s.assertForbidden("fetch_image_location", memberErr)
	s.ErrorIs(hiddenErr, app.ErrImageNotFound)
	s.ErrorIs(missingErr, app.ErrImageNotFound)
}

func (s *imagePolicySuite) TestFetchLocationsListsStoredData() {
	service := caller(memberOwner, "service")
	admin := caller(memberStranger, "admin")

	active, activeErr := s.service.FetchLocations(service, s.private.ID)
	queued, queuedErr := s.service.FetchLocations(service, s.shared.ID)
	byAdmin, adminErr := s.service.FetchLocations(admin, s.private.ID)

	s.Require().NoError(activeErr)
	s.Require().NoError(queuedErr)
	s.Require().NoError(adminErr)
	want := []app.Location{{
		URL:      "file:///var/lib/glance/images/" + s.private.ID,
		Metadata: map[string]any{},
	}}
	s.Equal(want, active)
	s.Empty(queued)
	s.Equal(want, byAdmin)
}

func (s *imagePolicySuite) TestFetchLocationsKeepsDeactivatedImageLocation() {
	s.Require().NoError(s.service.Deactivate(asMember(memberOwner), s.private.ID))

	locations, err := s.service.FetchLocations(caller(memberOwner, "service"), s.private.ID)

	s.Require().NoError(err)
	s.Len(locations, 1)
}
