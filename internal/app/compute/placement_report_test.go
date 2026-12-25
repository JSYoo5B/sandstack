package compute_test

import (
	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/domain/placement"
)

// hostReports keeps the last report and counts them all.
type hostReports struct {
	count    int
	held     bool
	revision uint64
	claims   []placement.Claim
}

func (r *hostReports) ReportHost(host placement.Host, claims []placement.Claim) {
	r.count++
	r.held, r.revision, r.claims = true, host.Revision, claims
}

func (r *hostReports) RemoveHost(string) { r.held = false }

func (r *hostReports) HostReported(_ string, revision uint64) bool {
	return r.held && r.revision == revision
}

func (s *ServersSuite) TestReportPlacementReadsServersOnlyAfterAChange() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	s.softDeletedServer("held")
	records := &hostReports{}
	// Every request to the API does this before and after its handler.
	request := func() int {
		before := records.count
		s.servers.ReclaimDeleted()
		s.compute.ReportPlacement(records)
		s.compute.ReportPlacement(records)
		return records.count - before
	}

	first := request()
	claimed := len(records.claims)
	unchanged := request()
	serverID := s.bootFromImage("web", serverImage)
	booted := request()
	_, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	read := request()
	disabled := true
	s.compute.UpdateComputeHostService(app.ComputeServiceUpdate{Disabled: &disabled})
	afterDisabling := request()
	records.held = false
	lost := request()

	s.Equal(1, first)
	s.Zero(unchanged)
	s.Equal(1, booted)
	s.Len(records.claims, claimed+1)
	s.Zero(read)
	s.Equal(1, afterDisabling)
	s.Equal(1, lost, "a provider that a client deleted is reported again")
}
