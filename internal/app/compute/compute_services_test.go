package compute_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

func TestListComputeServicesReportsAtTheSandboxClock(t *testing.T) {
	now := time.Date(2026, time.December, 20, 1, 2, 3, 456789123, time.FixedZone("KST", 9*60*60))
	service := app.New(domain.Server{ID: "server"}, func() time.Time { return now }, nil)

	services := service.ListComputeServices()

	reported := time.Date(2026, time.December, 19, 16, 2, 3, 456789000, time.UTC)
	assert.Equal(t, []app.ComputeService{
		{ID: app.HypervisorServiceID, UUID: app.HypervisorServiceUUID, Binary: "nova-compute", Host: app.ComputeHost,
			Zone: app.DefaultAvailabilityZone, UpdatedAt: reported},
		{ID: 2, UUID: "1f0b9a3c-6c1e-4f43-9b1e-6a1c0b6f3a02", Binary: "nova-scheduler", Host: app.ComputeHost,
			Zone: app.InternalAvailabilityZone, UpdatedAt: reported},
		{ID: 3, UUID: "1f0b9a3c-6c1e-4f43-9b1e-6a1c0b6f3a03", Binary: "nova-conductor", Host: app.ComputeHost,
			Zone: app.InternalAvailabilityZone, UpdatedAt: reported},
	}, services)
}

func TestComputeHostServiceUpdatesFeedViews(t *testing.T) {
	now := time.Date(2026, time.December, 20, 1, 2, 3, 0, time.UTC)
	service := app.New(domain.Server{ID: "server"}, func() time.Time { return now }, nil)
	reason := "maintenance"
	disabled := true

	updated := service.UpdateComputeHostService(app.ComputeServiceUpdate{Disabled: &disabled, DisabledReason: &reason})
	hypervisor, err := service.GetHypervisor("1")
	require.NoError(t, err)

	assert.True(t, updated.Disabled)
	assert.Equal(t, &reason, updated.DisabledReason)
	assert.True(t, updated.Up())
	assert.Equal(t, updated, service.ListComputeServices()[0])
	assert.False(t, service.ListComputeServices()[1].Disabled)
	assert.True(t, hypervisor.ServiceDisabled)
	assert.Equal(t, &reason, hypervisor.DisabledReason)
	assert.Equal(t, []domain.AvailabilityZone{{Name: app.DefaultAvailabilityZone}}, service.ListAvailabilityZones())

	forced := true
	down := service.UpdateComputeHostService(app.ComputeServiceUpdate{ForcedDown: &forced})

	assert.True(t, down.Disabled)
	assert.False(t, down.Up())
	service.Reset()
	assert.Equal(t, app.ComputeService{
		ID: app.HypervisorServiceID, UUID: app.HypervisorServiceUUID, Binary: app.ComputeBinary,
		Host: app.ComputeHost, Zone: app.DefaultAvailabilityZone, UpdatedAt: now,
	}, service.ListComputeServices()[0])
	assert.Equal(t, []domain.AvailabilityZone{{Name: app.DefaultAvailabilityZone, Available: true}},
		service.ListAvailabilityZones())
}

func TestComputeServiceLookups(t *testing.T) {
	service := app.New(domain.Server{ID: "server"}, time.Now, nil)

	_, unmapped := service.FindComputeService("other", app.ComputeBinary)
	_, missingBinary := service.FindComputeService(app.ComputeHost, "nova-api")
	scheduler, err := service.FindComputeService(app.ComputeHost, "nova-scheduler")
	require.NoError(t, err)
	byUUID, uuidErr := service.GetComputeService(app.HypervisorServiceUUID)
	_, missingUUID := service.GetComputeService("00000000-0000-4000-8000-000000000000")

	assert.ErrorIs(t, unmapped, app.ErrServiceHostNotMapped)
	assert.ErrorIs(t, missingBinary, app.ErrServiceNotFound)
	assert.Equal(t, 2, scheduler.ID)
	require.NoError(t, uuidErr)
	assert.Equal(t, app.ComputeBinary, byUUID.Binary)
	assert.ErrorIs(t, missingUUID, app.ErrServiceNotFound)
}
