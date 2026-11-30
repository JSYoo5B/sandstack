package compute

const (
	maxInstances                = 10
	maxCores                    = 20
	maxRAMMiB                   = 50 * 1024
	maxInjectedFiles            = 5
	maxInjectedFileContentBytes = 10 * 1024
	unlimited                   = -1
)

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

func (s *Service) Limits(projectID string) Limits {
	return Limits{
		Instances:                maxInstances,
		Cores:                    maxCores,
		RAMMiB:                   maxRAMMiB,
		MetadataItems:            maxMetadataItems,
		InjectedFiles:            maxInjectedFiles,
		InjectedFileContentBytes: maxInjectedFileContentBytes,
		KeyPairs:                 maxKeyPairs,
		ServerGroups:             maxServerGroups,
		ServerGroupMembers:       maxServerGroupMembers,
		FloatingIPs:              unlimited,
		SecurityGroups:           unlimited,
		SecurityGroupRules:       unlimited,
		Usage:                    s.usage(projectID),
	}
}

func (s *Service) usage(projectID string) Usage {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var usage Usage
	for _, record := range s.servers {
		if record.server.ProjectID != projectID {
			continue
		}
		usage.Instances++
		if flavor, err := s.GetFlavor(record.server.FlavorID); err == nil {
			usage.Cores += flavor.VCPUs
			usage.RAMMiB += flavor.RAMMiB
		}
	}
	for _, group := range s.groups {
		if group.ProjectID == projectID {
			usage.ServerGroups++
		}
	}
	return usage
}
