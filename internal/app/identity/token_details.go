package identity

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var (
	ErrSubjectTokenNotFound     = errors.New("subject identity token not found")
	ErrUnrecognizedSubjectToken = fmt.Errorf("%w: unrecognized value", ErrSubjectTokenNotFound)
	ErrEmptySubjectToken        = errors.New("subject identity token is empty")
)

type SubjectTokenRequest struct {
	Caller       string
	Subject      *string
	AllowExpired bool
	Action       string
	AccessRules  string
}

func (s *Service) GetToken(request SubjectTokenRequest) (domain.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	subject, err := s.authorizeSubject(request)
	if err != nil {
		return domain.Token{}, err
	}
	if federation := subject.record.Federation; federation != nil {
		if _, found := s.resources.GetIdentityProvider(federation.IdentityProviderID); !found {
			return domain.Token{}, SubjectTokenError{
				Message: "Could not find Identity Provider: " + federation.IdentityProviderID + ".",
			}
		}
	}
	return subject.token(), nil
}

func (s *Service) RevokeToken(request SubjectTokenRequest, cascade bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	subject, err := s.authorizeSubject(request)
	if err != nil {
		return err
	}
	// Keystone validates the subject again without the caller's access rules version.
	// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/token/provider.py#L406-L407
	if !s.now().Before(subject.record.ExpiresAt) || !accessRulesSupported(subject, "") {
		return ErrSubjectTokenNotFound
	}
	s.store.RemoveAudit(subject.record.AuditID, cascade)
	s.emitRevocation(domain.RevocationEvent{AuditID: &subject.record.AuditID})
	if cascade && subject.record.AuditID != "" {
		s.emitRevocation(domain.RevocationEvent{AuditChainID: &subject.record.AuditID})
	}
	return nil
}

func accessRulesSupported(subject session, header string) bool {
	if subject.credential == nil || len(subject.credential.AccessRules) == 0 {
		return true
	}
	version, err := strconv.ParseFloat(strings.TrimSpace(header), 64)
	return err == nil && version >= 1.0
}

func (s *Service) authorizeSubject(request SubjectTokenRequest) (session, error) {
	caller, err := s.session(request.Caller)
	if err != nil {
		return session{}, err
	}
	policy := PolicyRequest{Action: request.Action}
	var subject session
	if request.Subject != nil {
		if subject, err = s.subject(*request.Subject, request.AllowExpired); err != nil {
			return session{}, err
		}
		if !accessRulesSupported(subject, request.AccessRules) {
			return session{}, ErrSubjectTokenNotFound
		}
		policy.Target = map[string]any{"token": map[string]any{
			"user_id": subject.user.ID,
			"user":    map[string]any{"domain": map[string]any{"id": subject.user.DomainID}},
		}}
	}
	if err := s.enforce(caller, policy); err != nil {
		return session{}, err
	}
	if request.Subject == nil {
		return session{}, ErrEmptySubjectToken
	}
	return subject, nil
}
