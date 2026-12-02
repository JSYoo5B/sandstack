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

func (s *ServersSuite) TestServerPaginationUsesNativeUUIDTiesAndLiveDetachedPages() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	ids := []string{"server-9", "server-1", "server-3", "server-5"}
	s.servers = app.NewServers(s.compute, s.images, s.network, s.volumes, s.keys, func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	}, func() string { return "password" })
	old := s.bootFromImage("old", serverImage)
	low := s.bootFromImage("low", serverImage)
	high := s.bootFromImage("high", serverImage)
	s.start = s.start.Add(time.Hour)
	newest := s.bootFromImage("newest", serverImage)
	want := []string{newest, low, high, old, "fixture"}
	page, err := s.servers.ListPage(serverProject, app.ServerListOptions{PageOptions: app.PageOptions{Limit: -1}})
	s.Require().NoError(err)
	s.Equal(want, pageServerIDs(page))
	s.Equal(want, serverIDs(s.servers.List(serverProject, app.ListFilter{})))
	baseline, err := s.servers.Get(serverProject, low)
	s.Require().NoError(err)
	s.Require().NoError(s.compute.SetStaleDetail(low, true))
	changed := "chosen"
	_, err = s.servers.UpdateName(serverProject, low, &changed)
	s.Require().NoError(err)
	s.Require().NoError(s.compute.SetUnavailableDetail(low, true))
	var marker string
	for _, id := range want {
		page, err = s.servers.ListPage(serverProject, app.ServerListOptions{PageOptions: app.PageOptions{Marker: marker, Limit: 1}})
		s.Require().NoError(err)
		s.Equal([]string{id}, pageServerIDs(page))
		s.Equal(id, page.NextMarker)
		basic, err := s.compute.ListBasicPage(serverProject, app.PageOptions{Marker: marker, Limit: 1})
		s.Require().NoError(err)
		s.Equal([]app.ServerSummary{{ID: id, Name: page.Servers[0].Name}}, basic.Servers)
		s.Equal(page.NextMarker, basic.NextMarker)
		if id == low {
			s.Equal(changed, page.Servers[0].Name)
			s.Require().NotNil(page.Servers[0].Metadata)
			page.Servers[0].Metadata["caller"] = "mutation"
		}
		marker = id
	}
	page, err = s.servers.ListPage(serverProject, app.ServerListOptions{PageOptions: app.PageOptions{Marker: marker, Limit: 1}})
	s.Require().NoError(err)
	s.NotNil(page.Servers)
	s.Empty(page.Servers)
	s.Empty(page.NextMarker)
	page, err = s.servers.ListPage(serverProject, app.ServerListOptions{PageOptions: app.PageOptions{
		Filter: app.ListFilter{Name: regexp.MustCompile("^chosen$")}, Marker: newest, Limit: 1,
	}})
	s.Require().NoError(err)
	s.Equal([]string{low}, pageServerIDs(page))
	s.NotContains(page.Servers[0].Metadata, "caller")
	_, err = s.servers.Get(serverProject, low)
	s.ErrorIs(err, app.ErrDetailUnavailable)
	frozen, err := s.servers.Get(serverProject, low)
	s.Require().NoError(err)
	s.Equal(baseline, frozen)
	s.Require().NoError(s.compute.SetStaleDetail(low, false))
	live, err := s.servers.Get(serverProject, low)
	s.Require().NoError(err)
	s.Equal(changed, live.Name)
}

func pageServerIDs(page app.ServerPage) []string {
	ids := make([]string, len(page.Servers))
	for i, server := range page.Servers {
		ids[i] = server.ID
	}
	return ids
}

func (s *ServersSuite) TestForeignServerMarkerAnchorsOnlyTheRequestingProjectsResults() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	older := s.bootFromImage("older", serverImage)
	s.start = s.start.Add(time.Hour)
	imageID, _ := s.prepareOtherProject()
	foreign, err := s.servers.Create(s.otherRequest("req-foreign"), app.ServerCreate{
		Name: "foreign", ImageID: imageID, FlavorID: app.FixtureFlavorID,
	})
	s.Require().NoError(err)
	s.start = s.start.Add(time.Hour)
	newer := s.bootFromImage("newer", serverImage)

	page, err := s.servers.ListPage(serverProject, app.ServerListOptions{PageOptions: app.PageOptions{Marker: foreign.Server.ID, Limit: -1}})
	s.Require().NoError(err)
	s.Equal([]string{older, "fixture"}, pageServerIDs(page))
	s.NotContains(pageServerIDs(page), foreign.Server.ID)
	s.NotContains(pageServerIDs(page), newer)
	for _, server := range page.Servers {
		s.Equal(serverProject, server.ProjectID)
	}
	basic, err := s.compute.ListBasicPage(serverProject, app.PageOptions{Marker: foreign.Server.ID, Limit: -1})
	s.Require().NoError(err)
	s.Require().Len(basic.Servers, 2)
	s.Equal(older, basic.Servers[0].ID)
	s.Equal("fixture", basic.Servers[1].ID)
}

func TestServerPaginationAcceptsGlobalMarkersAndValidatesBeforeZeroLimit(t *testing.T) {
	seed := domain.Server{ID: "foreign-marker", ProjectID: "foreign", CreatedAt: time.Unix(2, 0)}
	service := app.New(seed, time.Now, nil)
	page, err := service.ListPage("owner", app.PageOptions{Marker: seed.ID, Limit: -1})
	require.NoError(t, err)
	assert.NotNil(t, page.Servers)
	assert.Empty(t, page.Servers)
	_, err = service.ListPage("owner", app.PageOptions{Marker: "missing", Limit: 0})
	assert.ErrorIs(t, err, app.ErrServerMarkerNotFound)
	_, err = service.ListBasicPage("owner", app.PageOptions{Marker: "missing", Limit: 0})
	assert.ErrorIs(t, err, app.ErrServerMarkerNotFound)
	zero, err := service.ListBasicPage("owner", app.PageOptions{Marker: seed.ID, Limit: 0})
	require.NoError(t, err)
	assert.NotNil(t, zero.Servers)
	assert.Empty(t, zero.Servers)
	assert.Empty(t, zero.NextMarker)
}
