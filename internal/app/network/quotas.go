package network

const unlimitedQuota = -1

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

func (s *Service) Quota(string) QuotaSet {
	return DefaultQuota()
}

func (s *Service) QuotaDetails(projectID string) QuotaDetails {
	return QuotaDetails{Limit: s.Quota(projectID), Used: s.quotaUsage(projectID)}
}

func (s *Service) quotaUsage(projectID string) QuotaSet {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var used QuotaSet
	for _, network := range s.networks {
		if network.ProjectID == projectID {
			used.Network++
		}
	}
	for _, subnet := range s.subnets {
		if subnet.ProjectID == projectID {
			used.Subnet++
		}
	}
	for _, port := range s.ports {
		if port.ProjectID == projectID {
			used.Port++
		}
	}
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
