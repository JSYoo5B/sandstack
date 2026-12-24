package identity

type SubjectCheck int

const (
	SubjectAlways SubjectCheck = iota
	SubjectUnlessDomainScoped
	SubjectWhenSystemScoped
)

// CheckSubjectToken validates the subject token that Keystone reads while it
// enforces a policy without target data. An unusable caller is left to the
// request's own authentication.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/rbac_enforcer/enforcer.py#L433-L465
func (s *Service) CheckSubjectToken(request SubjectTokenRequest, check SubjectCheck) error {
	if request.Subject == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	caller, err := s.session(request.Caller)
	if err != nil {
		return nil
	}
	if check == SubjectUnlessDomainScoped && caller.domain != nil ||
		check == SubjectWhenSystemScoped && !caller.record.System {
		return nil
	}
	subject, err := s.subject(*request.Subject, request.AllowExpired)
	if err != nil {
		return err
	}
	if !accessRulesSupported(subject, request.AccessRules) {
		return ErrSubjectTokenNotFound
	}
	return nil
}
