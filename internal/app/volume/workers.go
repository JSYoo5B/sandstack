package volume

// CleanupService is a service that receives a worker cleanup request.
type CleanupService struct {
	ID     int
	Host   string
	Binary string
}

// CleanupFilter selects services for a worker cleanup request. Empty fields
// select every service.
type CleanupFilter struct {
	Host     string
	Binary   string
	Disabled *bool
}

// CleanupServices returns the running services matching the filter.
func (s *Service) CleanupServices(filter CleanupFilter) []CleanupService {
	matched := []CleanupService{}
	for i, service := range s.BlockServices() {
		if filter.Binary != "" && service.Binary != filter.Binary ||
			filter.Host != "" && !MatchesServiceHost(service.Host, filter.Host) ||
			filter.Disabled != nil && service.Disabled != *filter.Disabled {
			continue
		}
		matched = append(matched, CleanupService{ID: i + 1, Host: service.Host, Binary: service.Binary})
	}
	return matched
}
