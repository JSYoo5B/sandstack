package identity

// CheckSAMLAssertion reports why a token cannot be exchanged for an assertion
// to a service provider, up to the point of signing it.
func (s *Service) CheckSAMLAssertion(providerID, tokenID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	provider, err := s.serviceProvider(providerID)
	if err != nil {
		return err
	}
	if !provider.Enabled {
		return RefusedError{Message: "You are not authorized to perform the requested action."}
	}
	current, err := s.subject(tokenID, false)
	if err != nil {
		return err
	}
	if current.project == nil {
		return RefusedError{Message: "You are not authorized to perform the requested action: " +
			"Use a project scoped token when attempting to create a SAML assertion."}
	}
	return nil
}
