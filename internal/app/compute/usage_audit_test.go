package compute_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

func TestInstanceUsageAuditCoversTheLastCompletedMonth(t *testing.T) {
	month := func(year int, value time.Month) time.Time {
		return time.Date(year, value, 1, 0, 0, 0, 0, time.UTC)
	}
	now := time.Date(2026, time.January, 15, 3, 0, 0, 0, time.UTC)
	service := app.New(domain.Server{ID: "server"}, func() time.Time { return now }, nil)
	boundary := month(2026, time.March)
	later := boundary.Add(time.Microsecond)

	current := service.InstanceUsageAudit(nil)
	atBoundary := service.InstanceUsageAudit(&boundary)
	afterBoundary := service.InstanceUsageAudit(&later)

	assert.Equal(t, app.InstanceUsageAudit{
		PeriodBeginning: month(2025, time.December), PeriodEnding: month(2026, time.January),
		Hosts: []string{app.ComputeHost},
	}, current)
	assert.Equal(t, month(2026, time.February), atBoundary.PeriodEnding)
	assert.Equal(t, month(2026, time.March), afterBoundary.PeriodEnding)
}
