package compute

type Limits struct {
	Instances                int
	Cores                    int
	RAMMiB                   int
	MetadataItems            int
	InjectedFiles            int
	InjectedFileContentBytes int
	KeyPairs                 int
	ServerGroups             int
	ServerGroupMembers       int
	FloatingIPs              int
	SecurityGroups           int
	SecurityGroupRules       int
	Usage                    Usage
}

type Usage struct {
	Instances    int
	Cores        int
	RAMMiB       int
	ServerGroups int
}

// Limits reads the project's stored quota limits and usage.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/limits.py#L63-L76
func (s *Service) Limits(projectID string) Limits {
	s.mu.RLock()
	defer s.mu.RUnlock()

	limits := s.quotas.limits(projectID, "")
	usage := s.quotaUsage(projectID, "")
	return Limits{
		Instances:                limits[QuotaInstances],
		Cores:                    limits[QuotaCores],
		RAMMiB:                   limits[QuotaRAM],
		MetadataItems:            limits[QuotaMetadataItems],
		InjectedFiles:            limits[QuotaInjectedFiles],
		InjectedFileContentBytes: limits[QuotaInjectedFileContentBytes],
		KeyPairs:                 limits[QuotaKeyPairs],
		ServerGroups:             limits[QuotaServerGroups],
		ServerGroupMembers:       limits[QuotaServerGroupMembers],
		FloatingIPs:              limits[QuotaFloatingIPs],
		SecurityGroups:           limits[QuotaSecurityGroups],
		SecurityGroupRules:       limits[QuotaSecurityGroupRules],
		Usage: Usage{
			Instances:    usage[QuotaInstances],
			Cores:        usage[QuotaCores],
			RAMMiB:       usage[QuotaRAM],
			ServerGroups: usage[QuotaServerGroups],
		},
	}
}
