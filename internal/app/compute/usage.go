package compute

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var (
	ErrUsagePeriod         = errors.New("compute usage period starts after it ends")
	ErrUsageMarkerNotFound = errors.New("compute usage marker not found")
)

const usageStateTerminated = "terminated"

// UsagePeriod is the window of a usage report.
type UsagePeriod struct {
	Start time.Time
	Stop  time.Time
}

// UsageQuery selects the servers of a usage report. An empty ProjectID
// selects every project.
type UsageQuery struct {
	Period    UsagePeriod
	ProjectID string
	Marker    *string
	Limit     int
}

// ServerUsage is one server's usage within a period. EndedAt is zero until the
// server is deleted.
type ServerUsage struct {
	InstanceID string
	Name       string
	ProjectID  string
	Flavor     string
	RAMMiB     int
	LocalGiB   int
	VCPUs      int
	Hours      float64
	StartedAt  time.Time
	EndedAt    time.Time
	State      string
	Uptime     int64
}

// UsagePeriod completes a requested window with the current time and ends it
// no later than now.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/simple_tenant_usage.py#L198-L253
func (s *Service) UsagePeriod(start, stop *time.Time) (UsagePeriod, error) {
	now := s.now().UTC()
	period := UsagePeriod{Start: now, Stop: now}
	if start != nil {
		period.Start = *start
	}
	if stop != nil {
		period.Stop = *stop
	}
	// Nova reads the clock once per omitted bound, so two omitted bounds are ordered.
	if (start != nil || stop != nil) && !period.Start.Before(period.Stop) {
		return UsagePeriod{}, ErrUsagePeriod
	}
	if period.Stop.After(now) {
		period.Stop = now
	}
	return period, nil
}

// Usages returns the usage of the servers that ran within the period, deleted
// servers included, ordered by project and server ID.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L2053-L2103
func (s *Service) Usages(query UsageQuery) ([]ServerUsage, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var marker *domain.Server
	if query.Marker != nil {
		record, ok := s.servers[*query.Marker]
		if !ok {
			record, ok = s.deleted[*query.Marker]
		}
		if !ok {
			return nil, ErrUsageMarkerNotFound
		}
		marker = &record.server
	}

	var records []*serverRecord
	for _, stored := range []map[string]*serverRecord{s.servers, s.deleted} {
		for _, record := range stored {
			if usageSelects(query, record) && (marker == nil || compareUsed(record.server, *marker) > 0) {
				records = append(records, record)
			}
		}
	}
	slices.SortFunc(records, func(a, b *serverRecord) int { return compareUsed(a.server, b.server) })
	records = records[:min(query.Limit, len(records))]

	now := s.now().UTC()
	usages := make([]ServerUsage, len(records))
	for i, record := range records {
		usages[i] = serverUsage(record, query.Period, now)
	}
	return usages, nil
}

func usageSelects(query UsageQuery, record *serverRecord) bool {
	server, ended := record.server, record.server.TerminatedAt
	return !server.LaunchedAt.IsZero() && server.LaunchedAt.Before(query.Period.Stop) &&
		(ended.IsZero() || ended.After(query.Period.Start)) &&
		(query.ProjectID == "" || server.ProjectID == query.ProjectID)
}

func compareUsed(a, b domain.Server) int {
	return cmp.Or(strings.Compare(a.ProjectID, b.ProjectID), strings.Compare(a.ID, b.ID))
}

func serverUsage(record *serverRecord, period UsagePeriod, now time.Time) ServerUsage {
	server, ended := record.server, record.server.TerminatedAt
	start, stop, until := server.LaunchedAt, period.Stop, now
	if start.Before(period.Start) {
		start = period.Start
	}
	state, _, _ := ServerStates(server)
	if !ended.IsZero() {
		state, until = usageStateTerminated, ended
		if ended.Before(stop) {
			stop = ended
		}
	}
	return ServerUsage{
		InstanceID: server.ID,
		Name:       server.Name,
		ProjectID:  server.ProjectID,
		Flavor:     server.Flavor.Name,
		RAMMiB:     server.Flavor.RAMMiB,
		LocalGiB:   server.Flavor.DiskGiB + server.Flavor.EphemeralGiB,
		VCPUs:      server.Flavor.VCPUs,
		Hours:      stop.Sub(start).Hours(),
		StartedAt:  server.LaunchedAt,
		EndedAt:    ended,
		State:      state,
		Uptime:     int64(until.Sub(server.LaunchedAt) / time.Second),
	}
}
