package compute_test

import (
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/db/main/api.py#L1608-L1631
func (s *ServersSuite) TestChangesSinceSelectsLiveUpdatesWithCreationOrderedPages() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	older := s.bootFromImage("older", serverImage)
	s.start = s.start.Add(time.Hour)
	checkpoint := s.start
	newer := s.bootFromImage("newer", serverImage)
	active := domain.StatusActive
	image := serverImage
	flavor := app.FixtureFlavorID
	filter := app.ListFilter{ChangesSince: &checkpoint, Status: &active, Image: &image, Flavor: &flavor}

	s.Equal([]string{newer}, serverIDs(s.servers.List(serverProject, filter)))
	s.Empty(s.servers.List(otherProject, filter))
	baseline, err := s.servers.Get(serverProject, older)
	s.Require().NoError(err)
	s.Require().NoError(s.compute.SetStaleDetail(older, true))
	s.Require().NoError(s.compute.SetUnavailableDetail(older, true))
	s.start = s.start.Add(time.Hour)
	name := "renamed"
	_, err = s.servers.UpdateName(serverProject, older, &name)
	s.Require().NoError(err)

	// Updating the older server changes selection, not creation-based ordering.
	s.Equal([]string{newer, older}, serverIDs(s.servers.List(serverProject, filter)))
	filter.Name = regexp.MustCompile("^renamed$")
	s.Equal([]string{older}, serverIDs(s.servers.List(serverProject, filter)))
	filter.Name = nil
	page, err := s.servers.ListPage(serverProject, app.ServerListOptions{PageOptions: app.PageOptions{Filter: filter, Limit: 1}})
	s.Require().NoError(err)
	s.Equal([]string{newer}, pageServerIDs(page))
	s.Equal(newer, page.NextMarker)
	next, err := s.servers.ListPage(serverProject, app.ServerListOptions{PageOptions: app.PageOptions{
		Filter: filter, Marker: page.NextMarker, Limit: 1,
	}})
	s.Require().NoError(err)
	s.Require().Len(next.Servers, 1)
	s.Equal(older, next.Servers[0].ID)
	s.Equal(name, next.Servers[0].Name)
	s.Equal(s.start, next.Servers[0].UpdatedAt)
	basic, err := s.compute.ListBasicPage(serverProject, app.PageOptions{
		Filter: filter, Marker: newer, Limit: 1,
	})
	s.Require().NoError(err)
	s.Equal([]app.ServerSummary{{ID: older, Name: name}}, basic.Servers)
	afterCheckpoint := checkpoint.Add(time.Nanosecond)
	filter.ChangesSince = &afterCheckpoint
	s.Equal([]string{older}, serverIDs(s.servers.List(serverProject, filter)))
	future := s.start.Add(time.Hour)
	filter.ChangesSince = &future
	s.Empty(s.servers.List(serverProject, filter))
	_, err = s.servers.Get(serverProject, older)
	s.ErrorIs(err, app.ErrDetailUnavailable)
	frozen, err := s.servers.Get(serverProject, older)
	s.Require().NoError(err)
	s.Equal(baseline, frozen)
	s.Require().NoError(s.compute.SetStaleDetail(older, false))
	live, err := s.servers.Get(serverProject, older)
	s.Require().NoError(err)
	s.Equal(name, live.Name)
}

func TestChangesSinceExcludesUnknownUpdateTimeWithoutCreationFallback(t *testing.T) {
	now := time.Date(2026, time.December, 3, 4, 5, 6, 0, time.UTC)
	service := app.New(domain.Server{
		ID: "recent-created", ProjectID: "owner", CreatedAt: now,
	}, func() time.Time { return now }, nil)
	zero := time.Time{}
	filter := app.ListFilter{ChangesSince: &zero}

	assert.Len(t, service.List("owner", app.ListFilter{}), 1)
	assert.Empty(t, service.List("owner", filter))
	page, err := service.ListBasicPage("owner", app.PageOptions{Filter: filter, Limit: 1})
	require.NoError(t, err)
	assert.Empty(t, page.Servers)
	assert.Empty(t, page.NextMarker)

	name := "updated"
	_, err = service.UpdateName("owner", "recent-created", &name)
	require.NoError(t, err)
	assert.Len(t, service.List("owner", filter), 1)
	filter.ChangesSince = &now
	assert.Len(t, service.List("owner", filter), 1)
	after := now.Add(time.Nanosecond)
	filter.ChangesSince = &after
	assert.Empty(t, service.List("owner", filter))
}
