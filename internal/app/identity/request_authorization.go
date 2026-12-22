package identity

import (
	"net/http"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const serviceTokenRole = "service"

type ServiceRequest struct {
	Token        string
	ServiceToken string
	ServiceType  string
	Method       string
	Path         string
}

// AuthorizeServiceRequest applies what auth_token decides before a service sees
// a request. An invalid user token is left for the service to refuse.
func (s *Service) AuthorizeServiceRequest(request ServiceRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	serviceTokenValid := false
	// Keystone's own middleware names no service token roles.
	if request.ServiceToken != "" && request.ServiceType != "identity" {
		caller, err := s.session(strings.TrimSpace(request.ServiceToken))
		serviceTokenValid = err == nil && caller.hasRole(serviceTokenRole)
		// Glance delays the decision and reads only the user token's status.
		if !serviceTokenValid && request.ServiceType != "image" {
			return ErrInvalidToken
		}
	}
	current, err := s.session(request.Token)
	if err != nil || current.credential == nil || len(current.credential.AccessRules) == 0 {
		return nil
	}
	if request.ServiceType == "identity" && request.Method == http.MethodGet &&
		strings.HasSuffix(request.Path, "/v3/auth/tokens") {
		return nil
	}
	inCatalog := current.project != nil && slices.ContainsFunc(
		s.catalogFor(current.user.ID, current.project.ID),
		func(service domain.CatalogService) bool { return service.Type == request.ServiceType },
	)
	if !inCatalog {
		return ErrInvalidToken
	}
	if serviceTokenValid {
		return nil
	}
	if !domain.AccessRulesAllow(current.credential.AccessRules, request.ServiceType, request.Method, request.Path) {
		return ErrInvalidToken
	}
	return nil
}
