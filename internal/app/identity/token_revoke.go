package identity

func (s *Service) RevokeToken(callerID, subjectID string, allowExpired bool) error {
	return s.RevokeTokenWithCascade(callerID, subjectID, allowExpired, true)
}

func (s *Service) RevokeTokenWithCascade(callerID, subjectID string, allowExpired, cascade bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	subject, err := s.tokenDetails(callerID, subjectID, allowExpired)
	if err != nil {
		return err
	}
	// Keystone's revoke backend checks expiry again without the policy lookup's
	// allow_expired window before creating the revocation.
	if !s.now().Before(subject.ExpiresAt) {
		return ErrSubjectTokenNotFound
	}
	s.store.RemoveAudit(subject.AuditID, cascade)
	return nil
}
