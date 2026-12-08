package network

import (
	"errors"
	"math"
)

const unlimitedQuota = -1

var (
	ErrPortOverQuota       = errors.New("port quota exceeded")
	ErrInvalidPortQuota    = errors.New("port quota must be -1 or between 0 and 2147483647")
	ErrSubnetOverQuota     = errors.New("subnet quota exceeded")
	ErrInvalidSubnetQuota  = errors.New("subnet quota must be -1 or between 0 and 2147483647")
	ErrNetworkOverQuota    = errors.New("network quota exceeded")
	ErrInvalidNetworkQuota = errors.New("network quota must be -1 or between 0 and 2147483647")
)

type QuotaSet struct {
	Network           int
	Subnet            int
	SubnetPool        int
	Port              int
	Router            int
	FloatingIP        int
	SecurityGroup     int
	SecurityGroupRule int
	RBACPolicy        int
}

type QuotaDetails struct {
	Limit QuotaSet
	Used  QuotaSet
}

func DefaultQuota() QuotaSet {
	return QuotaSet{
		Network:           100,
		Subnet:            100,
		SubnetPool:        unlimitedQuota,
		Port:              500,
		Router:            10,
		FloatingIP:        50,
		SecurityGroup:     10,
		SecurityGroupRule: 100,
		RBACPolicy:        10,
	}
}

// SetNetworkQuota changes only the sandbox's per-project network limit. A nil
// limit removes the override; callers handle identity existence and transport.
func (s *Service) SetNetworkQuota(projectID string, limit *int) error {
	var value int
	if limit != nil {
		value = *limit
		if value < unlimitedQuota || value > math.MaxInt32 {
			return ErrInvalidNetworkQuota
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit == nil {
		delete(s.networkQuotaLimits, projectID)
	} else {
		s.networkQuotaLimits[projectID] = value
	}
	return nil
}

// SetSubnetQuota changes only the sandbox's per-project subnet limit. A nil
// limit removes the override; callers handle identity existence and transport.
func (s *Service) SetSubnetQuota(projectID string, limit *int) error {
	var value int
	if limit != nil {
		value = *limit
		if value < unlimitedQuota || value > math.MaxInt32 {
			return ErrInvalidSubnetQuota
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if limit == nil {
		delete(s.subnetQuotaLimits, projectID)
	} else {
		s.subnetQuotaLimits[projectID] = value
	}
	return nil
}

// SetPortQuota changes only the sandbox's per-project public port limit. A nil
// limit removes the override; callers handle identity existence and transport.
func (s *Service) SetPortQuota(projectID string, limit *int) error {
	var value int
	if limit != nil {
		value = *limit
		if value < unlimitedQuota || value > math.MaxInt32 {
			return ErrInvalidPortQuota
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if limit == nil {
		delete(s.portQuotaLimits, projectID)
	} else {
		s.portQuotaLimits[projectID] = value
	}
	return nil
}

func (s *Service) Quota(projectID string) QuotaSet {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.quotaLocked(projectID)
}

func (s *Service) quotaLocked(projectID string) QuotaSet {
	quota := DefaultQuota()
	if limit, exists := s.networkQuotaLimits[projectID]; exists {
		quota.Network = limit
	}
	if limit, exists := s.subnetQuotaLimits[projectID]; exists {
		quota.Subnet = limit
	}
	if limit, exists := s.portQuotaLimits[projectID]; exists {
		quota.Port = limit
	}
	return quota
}

func (s *Service) QuotaDetails(projectID string) QuotaDetails {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return QuotaDetails{Limit: s.quotaLocked(projectID), Used: s.quotaUsageLocked(projectID)}
}

func (s *Service) networkUsageLocked(projectID string) int {
	used := 0
	for _, network := range s.networks {
		if network.ProjectID == projectID {
			used++
		}
	}
	return used
}

func (s *Service) checkNetworkQuotaLocked(projectID string) error {
	limit := s.quotaLocked(projectID).Network
	if limit != unlimitedQuota && s.networkUsageLocked(projectID) >= limit {
		return ErrNetworkOverQuota
	}
	return nil
}

func (s *Service) subnetUsageLocked(projectID string) int {
	used := 0
	for _, subnet := range s.subnets {
		if subnet.ProjectID == projectID {
			used++
		}
	}
	return used
}

func (s *Service) checkSubnetQuotaLocked(projectID string) error {
	limit := s.quotaLocked(projectID).Subnet
	if limit != unlimitedQuota && s.subnetUsageLocked(projectID) >= limit {
		return ErrSubnetOverQuota
	}
	return nil
}

func (s *Service) portUsageLocked(projectID string) int {
	used := 0
	for _, port := range s.ports {
		if port.ProjectID == projectID {
			used++
		}
	}
	return used
}

func (s *Service) checkPortQuotaLocked(projectID string) error {
	limit := s.quotaLocked(projectID).Port
	if limit != unlimitedQuota && s.portUsageLocked(projectID) >= limit {
		return ErrPortOverQuota
	}
	return nil
}

func (s *Service) quotaUsageLocked(projectID string) QuotaSet {
	var used QuotaSet
	used.Network = s.networkUsageLocked(projectID)
	used.Subnet = s.subnetUsageLocked(projectID)
	used.Port = s.portUsageLocked(projectID)
	for _, router := range s.routers {
		if router.ProjectID == projectID {
			used.Router++
		}
	}
	for _, floatingIP := range s.floatingIPs {
		if floatingIP.ProjectID == projectID {
			used.FloatingIP++
		}
	}
	for _, group := range s.securityGroups {
		if group.ProjectID == projectID {
			used.SecurityGroup++
			used.SecurityGroupRule += len(group.Rules)
		}
	}
	for _, policy := range s.rbacPolicies {
		if policy.ProjectID == projectID {
			used.RBACPolicy++
		}
	}
	return used
}
