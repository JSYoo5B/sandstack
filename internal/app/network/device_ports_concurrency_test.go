package network_test

import (
	"sync"
	"sync/atomic"
	"testing"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCreatedDevicePortIsNeverBindableByAnotherDevice(t *testing.T) {
	var last atomic.Int64
	service := app.NewWithExternalNetwork(
		domain.Network{ID: fixtureID(1000), Name: "seed", ProjectID: "owner"},
		domain.Network{ID: fixtureID(2000), Name: "external", ProjectID: "admin"},
		domain.Subnet{},
		func() string { return fixtureID(int(10000 + last.Add(1))) },
	)
	network, err := service.Create("owner", "private", false)
	require.NoError(t, err)

	var stolen atomic.Int64
	done := make(chan struct{})
	var thieves sync.WaitGroup
	for range 4 {
		thieves.Add(1)
		go func() {
			defer thieves.Done()
			for {
				select {
				case <-done:
					return
				default:
				}
				id := fixtureID(int(10000 + last.Load()))
				if _, err := service.BindPort("owner", id, "thief", domain.DeviceOwnerCompute); err == nil {
					stolen.Add(1)
				}
			}
		}()
	}
	for range 50 {
		_, err := service.CreateDevicePort(app.Caller{ProjectID: "owner"}, network.ID, nil, nil, "server", domain.DeviceOwnerCompute)
		require.NoError(t, err)
	}
	close(done)
	thieves.Wait()

	assert.Zero(t, stolen.Load())
}
