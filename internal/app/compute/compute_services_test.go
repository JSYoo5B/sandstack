package compute_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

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
