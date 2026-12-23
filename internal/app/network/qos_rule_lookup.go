package network

func (s *Service) QoSRulePolicyID(ruleType, ruleID string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for id, item := range s.qosPolicies {
		for _, rule := range item.Rules {
			if rule.ID == ruleID && rule.Type == ruleType {
				return id, true
			}
		}
	}
	return "", false
}
