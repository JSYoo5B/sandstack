package identity

import (
	"errors"
	"maps"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var ErrNotImplemented = errors.New("identity action is not implemented")

type ForbiddenActionError struct {
	Action string
}

func (e ForbiddenActionError) Error() string {
	return "You are not authorized to perform the requested action: " + e.Action + "."
}

func (e ForbiddenActionError) Is(target error) bool {
	return target == ErrForbidden
}

type PolicyRequest struct {
	Action       string
	PathParams   map[string]string
	Target       map[string]any
	Body         map[string]any
	Filters      map[string]string
	DomainTarget bool
}

func (s *Service) Authorize(token string, request PolicyRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return err
	}
	return s.enforce(current, request)
}

func (s *Service) AuthorizePlaceholder(token string, request PolicyRequest) error {
	if err := s.Authorize(token, request); err != nil {
		return err
	}
	return ErrNotImplemented
}

func (s *Service) enforce(current session, request PolicyRequest) error {
	values := map[string]any{}
	for key, value := range request.PathParams {
		values[key] = value
	}
	if request.Target != nil {
		values["target"] = request.Target
	}
	if request.DomainTarget && current.domain != nil {
		values["target"] = map[string]any{"domain_id": current.domain.ID}
	}
	if len(request.Body) > 0 {
		values["request_body"] = maps.Clone(request.Body)
	}
	if len(request.Filters) > 0 {
		filters := map[string]any{}
		for key, value := range request.Filters {
			filters[key] = value
		}
		values["filter_attr"] = filters
	}
	if err := s.enforcer.Enforce(request.Action, policy.FlattenTarget(values), current.policyCredentials()); err != nil {
		return ForbiddenActionError{Action: request.Action}
	}
	return nil
}

func (c session) policyCredentials() map[string]any {
	credentials := policy.Credentials{
		UserID:       c.user.ID,
		UserDomainID: c.user.DomainID,
		Extra:        map[string]any{"token": c.policyToken()},
	}
	if c.project != nil {
		credentials.ProjectID = c.project.ID
		credentials.ProjectDomainID = c.project.DomainID
	}
	if c.domain != nil {
		credentials.DomainID = c.domain.ID
	}
	if c.record.System {
		credentials.SystemScope = domain.SystemAll
	}
	for _, role := range c.roles {
		credentials.Roles = append(credentials.Roles, role.Name)
	}
	return credentials.Values()
}

func (c session) policyToken() map[string]any {
	roles := make([]any, 0, len(c.roles))
	for _, role := range c.roles {
		roles = append(roles, map[string]any{"id": role.ID, "name": role.Name})
	}
	token := map[string]any{
		"methods": c.record.Methods,
		"user": map[string]any{
			"id":     c.user.ID,
			"name":   c.user.Name,
			"domain": map[string]any{"id": c.userDomain.ID, "name": c.userDomain.Name},
		},
	}
	switch {
	case c.record.System:
		token["system"] = map[string]any{"all": true}
		token["roles"] = roles
	case c.domain != nil:
		token["domain"] = map[string]any{"id": c.domain.ID, "name": c.domain.Name}
		token["roles"] = roles
	case c.project != nil:
		token["project"] = map[string]any{
			"id":     c.project.ID,
			"name":   c.project.Name,
			"domain": map[string]any{"id": c.projectDomain.ID, "name": c.projectDomain.Name},
		}
		token["is_domain"] = c.project.IsDomain
		token["roles"] = roles
	}
	return token
}

func ProjectTarget(project domain.ProjectRecord) map[string]any {
	target := attributes(project.Extra)
	target["id"] = project.ID
	target["name"] = project.Name
	target["domain_id"] = nilIfEmpty(project.DomainID)
	target["description"] = stringOrNil(project.Description)
	target["enabled"] = project.Enabled
	target["parent_id"] = nilIfEmpty(project.ParentID)
	target["is_domain"] = project.IsDomain
	tags := make([]any, 0, len(project.Tags))
	for _, tag := range project.Tags {
		tags = append(tags, tag)
	}
	target["tags"] = tags
	target["options"] = attributes(project.Options)
	return target
}

func DomainTarget(record domain.DomainRecord) map[string]any {
	target := attributes(record.Extra)
	target["id"] = record.ID
	target["name"] = record.Name
	target["description"] = stringOrNil(record.Description)
	target["enabled"] = record.Enabled
	target["options"] = attributes(record.Options)
	return target
}

func UserTarget(user domain.UserRecord) map[string]any {
	target := attributes(user.Extra)
	target["id"] = user.ID
	target["name"] = user.Name
	target["domain_id"] = user.DomainID
	target["enabled"] = user.Enabled
	target["options"] = attributes(user.Options)
	target["password_expires_at"] = nil
	if expiresAt := user.PasswordExpiresAt(); expiresAt != nil {
		target["password_expires_at"] = *expiresAt
	}
	if user.DefaultProjectID != "" {
		target["default_project_id"] = user.DefaultProjectID
	}
	return target
}

func RoleTarget(role domain.RoleRecord) map[string]any {
	target := attributes(role.Extra)
	target["id"] = role.ID
	target["name"] = role.Name
	target["domain_id"] = nilIfEmpty(role.DomainID)
	target["description"] = stringOrNil(role.Description)
	target["options"] = attributes(role.Options)
	return target
}

func GroupTarget(group domain.GroupRecord) map[string]any {
	target := attributes(group.Extra)
	target["id"] = group.ID
	target["name"] = group.Name
	target["domain_id"] = group.DomainID
	target["description"] = stringOrNil(group.Description)
	return target
}

func attributes(values domain.Attributes) map[string]any {
	cloned := map[string]any(values.Clone())
	if cloned == nil {
		cloned = map[string]any{}
	}
	return cloned
}

func stringOrNil(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func nilIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}
