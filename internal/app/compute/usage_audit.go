package compute

import "time"

// InstanceUsageAudit is the audit task summary of one completed period.
type InstanceUsageAudit struct {
	PeriodBeginning time.Time
	PeriodEnding    time.Time
	Hosts           []string
}

// InstanceUsageAudit returns the month most recently completed before the
// time, or before now when the time is nil. No compute host runs the audit
// task, so the summary carries only the period and the hosts.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/utils.py#L120-L220
func (s *Service) InstanceUsageAudit(before *time.Time) InstanceUsageAudit {
	moment := s.now().UTC()
	if before != nil {
		moment = *before
	}
	end := time.Date(moment.Year(), moment.Month(), 1, 0, 0, 0, 0, time.UTC)
	if !end.Before(moment) {
		end = end.AddDate(0, -1, 0)
	}
	hosts := []string{ComputeHost}
	if s.computeHost.gone() {
		hosts = []string{}
	}
	return InstanceUsageAudit{
		PeriodBeginning: end.AddDate(0, -1, 0),
		PeriodEnding:    end,
		Hosts:           hosts,
	}
}
