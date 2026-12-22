package compute

import (
	"errors"
	"strconv"
	"unicode/utf8"
)

var ErrPersonalityQuota = errors.New("personality quota exceeded")

// InjectedFile is a personality file, with its contents still encoded.
type InjectedFile struct {
	Path     string
	Contents string
}

// checkInjectedFileQuota returns Nova's message for the first limit the
// files exceed, or "".
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L479-L528
func (s *Service) checkInjectedFileQuota(projectID, userID string, files []InjectedFile) string {
	if len(files) == 0 {
		return ""
	}
	limit := func(resource string, value int) (int, bool) {
		project := s.quotas.projectLimit(projectID, resource)
		user := s.quotas.userLimit(projectID, userID, resource)
		switch {
		case !quotaAllows(project, value):
			return project, false
		case !quotaAllows(user, value):
			return user, false
		}
		return 0, true
	}
	if _, ok := limit(QuotaInjectedFiles, len(files)); !ok {
		return "Personality file limit exceeded"
	}
	var path, content int
	for _, file := range files {
		path = max(path, utf8.RuneCountInString(file.Path))
		content = max(content, len(file.Contents))
	}
	if allowed, ok := limit(QuotaInjectedFilePathBytes, path); !ok {
		return "Personality file path exceeds maximum " + strconv.Itoa(allowed)
	}
	if allowed, ok := limit(QuotaInjectedFileContentBytes, content); !ok {
		return "Personality file content exceeds maximum " + strconv.Itoa(allowed)
	}
	return ""
}

func (s *Service) injectedFileQuotaUnlocked(projectID, userID string, files []InjectedFile) string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.checkInjectedFileQuota(projectID, userID, files)
}
