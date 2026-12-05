package identity

import domain "github.com/JSYoo5B/sandstack/internal/domain/identity"

func (s *Service) purgeUserDelegations(userID string) {
	s.purgeApplicationCredentials(userID)
	if s.credentialRecords != nil {
		s.credentialRecords.RemoveUser(userID)
	}
	s.purgeTrusts(func(trust domain.TrustRecord) bool {
		return trust.TrustorUserID == userID || trust.TrusteeUserID == userID
	})
}

func (s *Service) purgeProjectDelegations(projectID string) {
	if s.credentialRecords != nil {
		s.credentialRecords.RemoveProject(projectID)
	}
	s.purgeTrusts(func(trust domain.TrustRecord) bool { return trust.ProjectID == projectID })
}
