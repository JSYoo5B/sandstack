package compute

import (
	"testing"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUsagesCountHoursWithinThePeriod(t *testing.T) {
	launched := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	now := launched
	service := New(domain.Server{
		ID: "server", ProjectID: "project", State: domain.StatusShutoff, LaunchedAt: launched,
	}, func() time.Time { return now }, nil)
	record := service.servers["server"]
	record.server.TerminatedAt = launched.Add(10 * time.Hour)
	service.deleted["server"] = record
	delete(service.servers, "server")
	now = launched.Add(24 * time.Hour)
	start, stop := launched.Add(4*time.Hour), launched.Add(48*time.Hour)

	period, err := service.UsagePeriod(&start, &stop)
	require.NoError(t, err)
	usages, err := service.Usages(UsageQuery{Period: period, Limit: 10})
	require.NoError(t, err)
	after, err := service.Usages(UsageQuery{
		Period: UsagePeriod{Start: record.server.TerminatedAt, Stop: now}, Limit: 10,
	})
	require.NoError(t, err)

	assert.Equal(t, now, period.Stop)
	require.Len(t, usages, 1)
	assert.InDelta(t, 6, usages[0].Hours, 1e-9)
	assert.Equal(t, int64(36000), usages[0].Uptime)
	assert.Equal(t, "terminated", usages[0].State)
	assert.Empty(t, after)

	service.Reset()
	assert.Empty(t, service.deleted)
}

func TestUsagePeriodOrdersItsBounds(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	service := New(domain.Server{ID: "server"}, func() time.Time { return now }, nil)
	past := now.Add(-time.Hour)

	omitted, err := service.UsagePeriod(nil, nil)
	require.NoError(t, err)
	_, sameErr := service.UsagePeriod(&past, &past)
	_, endedErr := service.UsagePeriod(nil, &past)

	assert.Equal(t, UsagePeriod{Start: now, Stop: now}, omitted)
	assert.ErrorIs(t, sameErr, ErrUsagePeriod)
	assert.ErrorIs(t, endedErr, ErrUsagePeriod)
}
