package network

// checkQoSTarget refuses a new policy that the caller cannot see. Floating IPs
// and router gateways report it as missing rather than as not removable.
func (s *Service) checkQoSTarget(attachment *QoSAttachment) error {
	if attachment == nil {
		return nil
	}
	return s.checkQoSAttachment("", attachment)
}

func (s *Service) routerGatewayQoS(current string, change RouterGatewayUpdate) (string, error) {
	requested := change.QoS
	if change.NetworkID == "" {
		if requested == nil {
			return "", nil
		}
		requested = &QoSAttachment{ProjectID: requested.ProjectID, AllProjects: requested.AllProjects}
	}
	if requested == nil || requested.PolicyID == current {
		return current, nil
	}
	if current != "" {
		old := &QoSAttachment{PolicyID: current, ProjectID: requested.ProjectID, AllProjects: requested.AllProjects}
		if err := s.checkQoSTarget(old); err != nil {
			return "", err
		}
	}
	if err := s.checkQoSTarget(requested); err != nil {
		return "", err
	}
	return requested.PolicyID, nil
}

func (s *Service) NetworkHasQoSPolicy(networkID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.networks[networkID].QoSPolicyID != ""
}
