package identity

import (
	"net/http"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const (
	serviceTokenRole = "service"
	// HTTP header values cannot carry NUL, so no client can send this mark.
	allowExpiredMark = "\x00allow_expired"
)

type ServiceRequest struct {
	Token        string
	ServiceToken string
	ServiceType  string
	Method       string
	Path         string
}

// ServiceAuthorization holds the user token that the service validates and the
// roles of a valid service token.
type ServiceAuthorization struct {
	Token        string
	ServiceRoles []string
}

// AuthorizeServiceRequest applies what auth_token decides before a service sees
// a request. A missing or invalid user token is refused here unless the service
// decides for itself.
// https://github.com/openstack/keystonemiddleware/blob/eb759f0972cd82615e28f65370a339b364096461/keystonemiddleware/auth_token/__init__.py#L836-L884
func (s *Service) AuthorizeServiceRequest(request ServiceRequest) (ServiceAuthorization, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var serviceRoles []string
	// Keystone's own middleware names no service token roles.
	if request.ServiceToken != "" && request.ServiceType != "identity" {
		caller, err := s.session(strings.TrimSpace(request.ServiceToken))
		if err == nil && caller.hasRole(serviceTokenRole) {
			for _, role := range caller.roles {
				serviceRoles = append(serviceRoles, role.Name)
			}
		}
		// Glance delays the decision and reads only the user token's status.
		if len(serviceRoles) == 0 && request.ServiceType != "image" {
			return ServiceAuthorization{}, ErrInvalidToken
		}
	}
	token, err := s.authorizeUserToken(request, len(serviceRoles) > 0)
	if err != nil {
		return ServiceAuthorization{}, err
	}
	return ServiceAuthorization{Token: token, ServiceRoles: serviceRoles}, nil
}

func (s *Service) authorizeUserToken(request ServiceRequest, serviceTokenValid bool) (string, error) {
	userToken := request.Token
	current, err := s.session(userToken)
	if err != nil && serviceTokenValid && userToken != "" {
		userToken += allowExpiredMark
		current, err = s.session(userToken)
	}
	if err != nil {
		if rejectsUnconfirmedTokens(request.ServiceType) {
			return "", ErrInvalidToken
		}
		return request.Token, nil
	}
	if current.credential == nil || len(current.credential.AccessRules) == 0 {
		return userToken, nil
	}
	if request.ServiceType == "identity" && request.Method == http.MethodGet &&
		strings.HasSuffix(request.Path, "/v3/auth/tokens") {
		return userToken, nil
	}
	inCatalog := current.project != nil && slices.ContainsFunc(
		s.catalogFor(current.user.ID, current.project.ID),
		func(service domain.CatalogService) bool { return service.Type == request.ServiceType },
	)
	if !inCatalog {
		return "", ErrInvalidToken
	}
	if serviceTokenValid {
		return userToken, nil
	}
	if !domain.AccessRulesAllow(current.credential.AccessRules, request.ServiceType, request.Method, request.Path) {
		return "", ErrInvalidToken
	}
	return userToken, nil
}

// Glance delays the decision to its own context middleware, and Keystone
// reports its own token errors.
func rejectsUnconfirmedTokens(serviceType string) bool {
	switch serviceType {
	case "compute", "network", "block-storage", "key-manager", "load-balancer", "dns",
		"placement", "baremetal":
		return true
	default:
		return false
	}
}
