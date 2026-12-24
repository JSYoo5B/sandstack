package network

import (
	"cmp"
	"errors"
	"math"
)

const unlimitedQuota = -1

var (
	ErrSecurityGroupRuleOverQuota    = errors.New("security group rule quota exceeded")
	ErrInvalidSecurityGroupRuleQuota = errors.New("security group rule quota must be -1 or between 0 and 2147483647")
	ErrRBACPolicyOverQuota           = errors.New("RBAC policy quota exceeded")
	ErrInvalidRBACPolicyQuota        = errors.New("RBAC policy quota must be -1 or between 0 and 2147483647")
	ErrSecurityGroupOverQuota        = errors.New("security group quota exceeded")
	ErrInvalidSecurityGroupQuota     = errors.New("security group quota must be -1 or between 0 and 2147483647")
	ErrFloatingIPOverQuota           = errors.New("floating IP quota exceeded")
	ErrInvalidFloatingIPQuota        = errors.New("floating IP quota must be -1 or between 0 and 2147483647")
	ErrRouterOverQuota               = errors.New("router quota exceeded")
	ErrRouterRouteOverQuota          = errors.New("router route quota exceeded")
	ErrInvalidRouterQuota            = errors.New("router quota must be -1 or between 0 and 2147483647")
	ErrPortOverQuota                 = errors.New("port quota exceeded")
	ErrInvalidPortQuota              = errors.New("port quota must be -1 or between 0 and 2147483647")
	ErrSubnetOverQuota               = errors.New("subnet quota exceeded")
	ErrInvalidSubnetQuota            = errors.New("subnet quota must be -1 or between 0 and 2147483647")
	ErrNetworkOverQuota              = errors.New("network quota exceeded")
	ErrSubnetPoolCountOverQuota      = errors.New("subnet pool quota exceeded")
	ErrTrunkOverQuota                = errors.New("trunk quota exceeded")
	ErrInvalidNetworkQuota           = errors.New("network quota must be -1 or between 0 and 2147483647")
)

type QuotaSet struct {
	Network           int
	Subnet            int
	SubnetPool        int
	Port              int
	Router            int
	RouterRoute       int
	FloatingIP        int
	SecurityGroup     int
	SecurityGroupRule int
	RBACPolicy        int
	Trunk             int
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
		RouterRoute:       30,
		FloatingIP:        50,
		SecurityGroup:     10,
		SecurityGroupRule: 100,
		RBACPolicy:        10,
		Trunk:             unlimitedQuota,
	}
}

// SetNetworkQuota changes the sandbox's per-project network limit. A nil
// limit removes the override; callers handle identity existence and transport.
func (s *Service) SetNetworkQuota(projectID string, limit *int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return setQuotaOverrideLocked(s.networkQuotaLimits, projectID, limit, ErrInvalidNetworkQuota)
}

// SetSubnetQuota changes the sandbox's per-project subnet limit. A nil
// limit removes the override; callers handle identity existence and transport.
func (s *Service) SetSubnetQuota(projectID string, limit *int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return setQuotaOverrideLocked(s.subnetQuotaLimits, projectID, limit, ErrInvalidSubnetQuota)
}

// SetPortQuota changes the sandbox's per-project port limit. A nil
// limit removes the override; callers handle identity existence and transport.
func (s *Service) SetPortQuota(projectID string, limit *int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return setQuotaOverrideLocked(s.portQuotaLimits, projectID, limit, ErrInvalidPortQuota)
}

// SetRouterQuota changes the sandbox's per-project router limit. A nil
// limit removes the override; callers handle identity existence and transport.
func (s *Service) SetRouterQuota(projectID string, limit *int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return setQuotaOverrideLocked(s.routerQuotaLimits, projectID, limit, ErrInvalidRouterQuota)
}

// SetFloatingIPQuota changes the sandbox's per-project floating-IP limit. A nil
// limit removes the override; callers handle identity existence and transport.
func (s *Service) SetFloatingIPQuota(projectID string, limit *int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return setQuotaOverrideLocked(s.floatingIPQuotaLimits, projectID, limit, ErrInvalidFloatingIPQuota)
}

// SetSecurityGroupQuota changes the sandbox's per-project public group limit.
// A nil limit removes the override; callers handle identity and transport.
func (s *Service) SetSecurityGroupQuota(projectID string, limit *int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return setQuotaOverrideLocked(s.securityGroupQuotaLimits, projectID, limit, ErrInvalidSecurityGroupQuota)
}

// SetRBACPolicyQuota changes the sandbox's per-project manual policy limit.
// A nil limit removes the override; callers handle identity and transport.
func (s *Service) SetRBACPolicyQuota(projectID string, limit *int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return setQuotaOverrideLocked(s.rbacPolicyQuotaLimits, projectID, limit, ErrInvalidRBACPolicyQuota)
}

// SetSecurityGroupRuleQuota changes the sandbox's per-project rule limit.
// A nil limit removes the override; callers handle identity and transport.
func (s *Service) SetSecurityGroupRuleQuota(projectID string, limit *int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return setQuotaOverrideLocked(s.securityGroupRuleQuotaLimits, projectID, limit, ErrInvalidSecurityGroupRuleQuota)
}

// setQuotaOverrideLocked receives a map only after the service lock is held,
// so reset cannot replace it between selection and mutation.
func setQuotaOverrideLocked(overrides map[string]int, projectID string, limit *int, invalid error) error {
	if limit == nil {
		delete(overrides, projectID)
		return nil
	}
	value := *limit
	if value < unlimitedQuota || value > math.MaxInt32 {
		return invalid
	}
	overrides[projectID] = value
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
	if limit, exists := s.subnetPoolQuotaLimits[projectID]; exists {
		quota.SubnetPool = limit
	}
	if limit, exists := s.portQuotaLimits[projectID]; exists {
		quota.Port = limit
	}
	if limit, exists := s.routerQuotaLimits[projectID]; exists {
		quota.Router = limit
	}
	if limit, exists := s.routerRouteQuotaLimits[projectID]; exists {
		quota.RouterRoute = limit
	}
	if limit, exists := s.floatingIPQuotaLimits[projectID]; exists {
		quota.FloatingIP = limit
	}
	if limit, exists := s.securityGroupQuotaLimits[projectID]; exists {
		quota.SecurityGroup = limit
	}
	if limit, exists := s.rbacPolicyQuotaLimits[projectID]; exists {
		quota.RBACPolicy = limit
	}
	if limit, exists := s.securityGroupRuleQuotaLimits[projectID]; exists {
		quota.SecurityGroupRule = limit
	}
	if limit, exists := s.trunkQuotaLimits[projectID]; exists {
		quota.Trunk = limit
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
	if !s.unmetered && limit != unlimitedQuota && s.networkUsageLocked(projectID) >= limit {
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
	if !s.unmetered && limit != unlimitedQuota && s.subnetUsageLocked(projectID) >= limit {
		return ErrSubnetOverQuota
	}
	return nil
}

func (s *Service) subnetPoolUsageLocked(projectID string) int {
	used := 0
	for _, pool := range s.subnetPools {
		if pool.ProjectID == projectID {
			used++
		}
	}
	return used
}

func (s *Service) checkSubnetPoolQuotaLocked(projectID string) error {
	limit := s.quotaLocked(projectID).SubnetPool
	if limit != unlimitedQuota && s.subnetPoolUsageLocked(projectID) >= limit {
		return ErrSubnetPoolCountOverQuota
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

// PortQuotaUsage returns the project's port count and port limit.
func (s *Service) PortQuotaUsage(projectID string) (int, int) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.portUsageLocked(projectID), s.quotaLocked(projectID).Port
}

func (s *Service) checkPortQuotaLocked(projectID string) error {
	limit := s.quotaLocked(projectID).Port
	if limit != unlimitedQuota && s.portUsageLocked(projectID) >= limit {
		return ErrPortOverQuota
	}
	return nil
}

func (s *Service) routerUsageLocked(projectID string) int {
	used := 0
	for _, router := range s.routers {
		if router.ProjectID == projectID {
			used++
		}
	}
	return used
}

func (s *Service) checkRouterQuotaLocked(projectID string) error {
	limit := s.quotaLocked(projectID).Router
	if !s.unmetered && limit != unlimitedQuota && s.routerUsageLocked(projectID) >= limit {
		return ErrRouterOverQuota
	}
	return nil
}

func (s *Service) floatingIPUsageLocked(projectID string) int {
	used := 0
	for _, floatingIP := range s.floatingIPs {
		if floatingIP.ProjectID == projectID {
			used++
		}
	}
	return used
}

func (s *Service) checkFloatingIPQuotaLocked(projectID string) error {
	limit := s.quotaLocked(projectID).FloatingIP
	if limit != unlimitedQuota && s.floatingIPUsageLocked(projectID) >= limit {
		return ErrFloatingIPOverQuota
	}
	return nil
}

func (s *Service) securityGroupUsageLocked(projectID string) int {
	used := 0
	for _, group := range s.securityGroups {
		if group.ProjectID == projectID {
			used++
		}
	}
	return used
}

func (s *Service) checkSecurityGroupQuotaLocked(projectID string) error {
	limit := s.quotaLocked(projectID).SecurityGroup
	if limit != unlimitedQuota && s.securityGroupUsageLocked(projectID) >= limit {
		return ErrSecurityGroupOverQuota
	}
	return nil
}

func (s *Service) rbacPolicyUsageLocked(projectID string) int {
	used := 0
	for _, policy := range s.rbacPolicies {
		if policy.ProjectID == projectID {
			used++
		}
	}
	return used
}

func (s *Service) checkRBACPolicyQuotaLocked(projectID string) error {
	limit := s.quotaLocked(projectID).RBACPolicy
	if limit != unlimitedQuota && s.rbacPolicyUsageLocked(projectID) >= limit {
		return ErrRBACPolicyOverQuota
	}
	return nil
}

func (s *Service) securityGroupRuleUsageLocked(projectID string) int {
	used := 0
	for _, group := range s.securityGroups {
		for _, rule := range group.Rules {
			if cmp.Or(rule.ProjectID, group.ProjectID) == projectID {
				used++
			}
		}
	}
	return used
}

func (s *Service) checkSecurityGroupRuleQuotaLocked(projectID string, requested int) error {
	limit := s.quotaLocked(projectID).SecurityGroupRule
	if limit != unlimitedQuota && requested > limit-s.securityGroupRuleUsageLocked(projectID) {
		return ErrSecurityGroupRuleOverQuota
	}
	return nil
}

func (s *Service) trunkUsageLocked(projectID string) int {
	used := 0
	for _, trunk := range s.trunks {
		if trunk.ProjectID == projectID {
			used++
		}
	}
	return used
}

func (s *Service) checkTrunkQuotaLocked(projectID string) error {
	limit := s.quotaLocked(projectID).Trunk
	if limit != unlimitedQuota && s.trunkUsageLocked(projectID) >= limit {
		return ErrTrunkOverQuota
	}
	return nil
}

func (s *Service) quotaUsageLocked(projectID string) QuotaSet {
	var used QuotaSet
	used.Network = s.networkUsageLocked(projectID)
	used.Subnet = s.subnetUsageLocked(projectID)
	used.SubnetPool = s.subnetPoolUsageLocked(projectID)
	used.Port = s.portUsageLocked(projectID)
	used.Router = s.routerUsageLocked(projectID)
	used.FloatingIP = s.floatingIPUsageLocked(projectID)
	used.SecurityGroup = s.securityGroupUsageLocked(projectID)
	used.SecurityGroupRule = s.securityGroupRuleUsageLocked(projectID)
	used.RBACPolicy = s.rbacPolicyUsageLocked(projectID)
	used.Trunk = s.trunkUsageLocked(projectID)
	return used
}

func (s *Service) WithinQuota(resource, projectID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var err error
	switch resource {
	case "network":
		err = s.checkNetworkQuotaLocked(projectID)
	case "subnet":
		err = s.checkSubnetQuotaLocked(projectID)
	case "port":
		err = s.checkPortQuotaLocked(projectID)
	}
	return err == nil
}
