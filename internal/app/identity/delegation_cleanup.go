package identity

import domain "github.com/JSYoo5B/sandstack/internal/domain/identity"

// purgeUserDelegations runs with the service mutex held.
func (s *Service) purgeUserDelegations(userID string) {
	for _, credential := range s.credentials.List(userID, "") {
		s.credentials.Remove(credential.ID)
	}
	if s.ec2Credentials != nil {
		s.ec2Credentials.RemoveUser(userID)
	}
	s.purgeTrusts(func(trust domain.TrustRecord) bool {
		return trust.TrustorUserID == userID || trust.TrusteeUserID == userID
	})
}

// purgeProjectDelegations runs with the service mutex held.
func (s *Service) purgeProjectDelegations(projectID string) {
	if s.ec2Credentials != nil {
		s.ec2Credentials.RemoveProject(projectID)
	}
	s.purgeTrusts(func(trust domain.TrustRecord) bool { return trust.ProjectID == projectID })
}
