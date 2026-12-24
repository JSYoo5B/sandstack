package dns

import (
	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

func (s *Service) projectQuotas(projectID string) domain.Quotas {
	if quotas, ok := s.quotas[projectID]; ok {
		return quotas
	}
	return domain.DefaultQuotas()
}

func (s *Service) checkLimit(projectID, resource string, wanted int) error {
	quotas := s.projectQuotas(projectID)
	if limit := *quotas.Limit(resource); limit >= 0 && int64(wanted) > limit {
		return &Error{Kind: KindOverQuota, Message: "Quota exceeded for " + resource + "."}
	}
	return nil
}

func (s *Service) checkZoneQuota(projectID string) error {
	owned := 0
	for _, zone := range s.zones {
		if zone.ProjectID == projectID {
			owned++
		}
	}
	return s.checkLimit(projectID, "zones", owned+1)
}

func (s *Service) checkRecordSetQuota(zone domain.Zone) error {
	return s.checkLimit(zone.ProjectID, "zone_recordsets", len(s.zoneRecordSets(zone.ID))+1)
}

// checkRecordQuota counts the records clients own. The SOA and NS records
// Designate manages are free.
func (s *Service) checkRecordQuota(zone domain.Zone, set domain.RecordSet) error {
	if set.Managed() || len(set.Records) == 0 {
		return nil
	}
	records := len(set.Records)
	for _, other := range s.zoneRecordSets(zone.ID) {
		if other.ID == set.ID {
			continue
		}
		for _, record := range other.Records {
			if !record.Managed {
				records++
			}
		}
	}
	if err := s.checkLimit(zone.ProjectID, "zone_records", records); err != nil {
		return err
	}
	return s.checkLimit(zone.ProjectID, "recordset_records", len(set.Records))
}

// GetQuotas reads a project's quotas. Another project's need the
// all-projects option.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py
func (s *Service) GetQuotas(caller Caller, projectID string) (domain.Quotas, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readQuotas(caller, projectID)
}

func (s *Service) readQuotas(caller Caller, projectID string) (domain.Quotas, error) {
	target := ownedBy(projectID)
	target["all_tenants"] = caller.AllProjects
	if err := s.check(caller, "get_quotas", target); err != nil {
		return domain.Quotas{}, err
	}
	if !caller.sees(projectID) {
		return domain.Quotas{}, &Error{Kind: KindForbidden}
	}
	return s.projectQuotas(projectID), nil
}

// Limits are the caller's own quotas, which need no policy.
func (s *Service) Limits(caller Caller) domain.Quotas {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.projectQuotas(caller.projectID())
}

func (s *Service) SetQuotas(caller Caller, projectID string, body any) (domain.Quotas, error) {
	object, err := requireObject(body)
	if err != nil {
		return domain.Quotas{}, err
	}
	limits := make(map[string]int64, len(object.names))
	for _, resource := range object.names {
		if new(domain.Quotas).Limit(resource) == nil {
			return domain.Quotas{}, unreadable(valueError("Field value %s is invalid", resource))
		}
		limit, err := readInteger("hard_limit", object.values[resource], -1, maxInteger)
		if err != nil {
			return domain.Quotas{}, unreadable(err)
		}
		if limit == nil {
			// The column refuses NULL, which Designate does not translate.
			return domain.Quotas{}, &Error{Kind: KindUnknown}
		}
		limits[resource] = *limit
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if caller.projectID() == "" && !caller.AllProjects {
		return domain.Quotas{}, &Error{
			Kind:    KindMissingProjectID,
			Message: "The all-projects flag must be used when using non-project scoped tokens.",
		}
	}
	if len(limits) > 0 {
		if err := s.check(caller, "set_quota", ownedBy(projectID)); err != nil {
			return domain.Quotas{}, err
		}
		if !caller.sees(projectID) {
			return domain.Quotas{}, &Error{Kind: KindForbidden}
		}
		quotas := s.projectQuotas(projectID)
		for resource, limit := range limits {
			*quotas.Limit(resource) = limit
		}
		s.quotas[projectID] = quotas
	}
	return s.readQuotas(caller, projectID)
}

func (s *Service) ResetQuotas(caller Caller, projectID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(caller, "reset_quotas", ownedBy(projectID)); err != nil {
		return err
	}
	delete(s.quotas, projectID)
	return nil
}
