package compute_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// A server that gave the volume back after Block Storage read it has nothing to swap.
func TestSwapMigratedVolumeSkipsDetachedServers(t *testing.T) {
	seed := domain.Server{ID: "server", ProjectID: "project", State: domain.StatusActive, Placed: true}
	newID := func() string { return "5e2a1ed4-7f0b-4a55-9a39-0e4f3dd0a001" }
	volumes := appvolume.New(volumedomain.Volume{ID: "volume", ProjectID: "project", Size: 1}, time.Now, newID)
	service := app.New(seed, time.Now, volumes)
	events := app.NewVolumeEvents(service, volumes, app.ActionRequest{Admin: true}, newID)
	_, err := volumes.Attach("project", "server", "volume")
	require.NoError(t, err)
	read, err := volumes.Lookup("project", "volume")
	require.NoError(t, err)
	require.NoError(t, volumes.Detach("server", "volume"))

	swapped := events.SwapMigratedVolume(read, false)

	actions, err := service.ListActions("project", "server")
	require.NoError(t, err)
	assert.True(t, swapped)
	assert.Empty(t, actions)
}
