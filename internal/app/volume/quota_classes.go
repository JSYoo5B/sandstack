package volume

// DefaultQuotaClass is the class that supplies every project's default quotas.
const DefaultQuotaClass = "default"

// QuotaClass returns the limits of the class, using the default class for the
// resources it does not set.
func (s *Service) QuotaClass(class string) []QuotaItem {
	names := s.QuotaResourceNames()
	s.mu.RLock()
	defer s.mu.RUnlock()

	items := make([]QuotaItem, len(names))
	for i, name := range names {
		limit, ok := s.quotaClasses[class][name]
		if !ok {
			limit = s.defaultQuotaLocked(name)
		}
		items[i] = QuotaItem{Resource: name, Limit: limit}
	}
	return items
}

// UpdateQuotaClass stores the limits of the class.
func (s *Service) UpdateQuotaClass(class string, limits map[string]int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.quotaClasses[class] == nil {
		s.quotaClasses[class] = map[string]int{}
	}
	for resource, limit := range limits {
		s.quotaClasses[class][resource] = limit
	}
}

func (s *Service) defaultQuotaLocked(resource string) int {
	if limit, ok := s.quotaClasses[DefaultQuotaClass][resource]; ok {
		return limit
	}
	return defaultQuota(resource)
}
