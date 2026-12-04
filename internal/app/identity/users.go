package identity

import (
	"fmt"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (s *Service) GetUser(token, userID string) (domain.UserRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return domain.UserRecord{}, err
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:get_user",
		PathParams: map[string]string{"user_id": userID},
		Target:     s.userTarget(userID),
	}); err != nil {
		return domain.UserRecord{}, err
	}
	user, found := s.resources.GetUser(userID)
	if !found {
		return domain.UserRecord{}, NotFoundError{Kind: "user", ID: userID}
	}
	return user, nil
}

func (s *Service) ListUserGroups(token, userID string, filter GroupFilter) ([]domain.GroupRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return nil, err
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:list_groups_for_user",
		PathParams: map[string]string{"user_id": userID},
		Target:     s.userTarget(userID),
		Filters:    GroupFilter{Names: filter.Names}.values(),
	}); err != nil {
		return nil, err
	}
	if _, found := s.resources.GetUser(userID); !found {
		return nil, NotFoundError{Kind: "user", ID: userID}
	}
	groups := slices.DeleteFunc(s.resources.ListUserGroups(userID), func(group domain.GroupRecord) bool {
		return !GroupFilter{Names: filter.Names}.matches(group) ||
			(current.domain != nil && group.DomainID != current.domain.ID)
	})
	if groups == nil {
		groups = []domain.GroupRecord{}
	}
	return groups, nil
}

func (s *Service) userTarget(userID string) map[string]any {
	user, found := s.resources.GetUser(userID)
	if !found {
		return map[string]any{}
	}
	return map[string]any{"user": UserTarget(user)}
}

func (s *Service) CreateUser(token string, request map[string]any) (domain.UserRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return domain.UserRecord{}, err
	}
	body, _ := request["user"].(map[string]any)
	if err := s.enforce(current, PolicyRequest{
		Action: "identity:create_user",
		Target: map[string]any{"user": body},
		Body:   request,
	}); err != nil {
		return domain.UserRecord{}, err
	}

	now := s.now()
	user := domain.UserRecord{Enabled: true, Options: domain.Attributes{}, CreatedAt: now}
	extra := domain.Attributes{}
	var password *string
	for key, value := range body {
		switch key {
		case "id":
		case "name":
			user.Name = strings.TrimSpace(value.(string))
		case "domain_id":
			user.DomainID, _ = value.(string)
		case "default_project_id":
			user.DefaultProjectID, _ = value.(string)
		case "enabled":
			user.Enabled = boolValue(value, true)
		case "password":
			if given, ok := value.(string); ok {
				password = &given
			}
		case "options":
			user.Options = attributesOf(value)
		case "federated":
			if identities, _ := value.([]any); len(identities) > 0 {
				provider, _ := identities[0].(map[string]any)
				return domain.UserRecord{}, ValidationError{
					Message: fmt.Sprintf("Could not find Identity Provider: %v", provider["idp_id"]),
				}
			}
		default:
			extra[key] = value
		}
	}
	user.Extra = extra
	if user.DomainID == "" {
		user.DomainID = DefaultDomainID
		if current.domain != nil {
			user.DomainID = current.domain.ID
		}
	}
	if _, found := s.resources.GetDomain(user.DomainID); !found {
		return domain.UserRecord{}, NotFoundError{Kind: "domain", ID: user.DomainID}
	}
	if user.DefaultProjectID != "" {
		if project, found := s.resources.GetProject(user.DefaultProjectID); found && project.IsDomain {
			return domain.UserRecord{}, ValidationError{
				Message: "User's default project ID cannot be a domain ID: " + user.DefaultProjectID,
			}
		}
	}
	if user.ID, err = s.newResourceID(); err != nil {
		return domain.UserRecord{}, err
	}
	if password != nil {
		user.Passwords = []domain.Password{newPassword(user.ID, *password, now, false)}
	}
	if !s.resources.CreateUser(user) {
		return domain.UserRecord{}, ConflictError{Kind: "user", Details: fmt.Sprintf(
			"Duplicate entry found with name %s at domain ID %s", user.Name, user.DomainID)}
	}
	created, _ := s.resources.GetUser(user.ID)
	return created, nil
}

func (s *Service) DeleteUser(token, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return err
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:delete_user",
		PathParams: map[string]string{"user_id": userID},
		Target:     s.userTarget(userID),
	}); err != nil {
		return err
	}
	if !s.resources.DeleteUser(userID) {
		return NotFoundError{Kind: "user", ID: userID}
	}
	for _, assignment := range s.resources.AssignmentGraph().Direct(domain.AssignmentFilter{
		UserID: userID, System: true,
	}) {
		s.resources.RemoveAssignment(assignment)
	}
	s.store.RemoveUser(userID)
	for _, credential := range s.credentials.List(userID, "") {
		s.credentials.Remove(credential.ID)
	}
	if s.ec2Credentials != nil {
		s.ec2Credentials.RemoveUser(userID)
	}
	return nil
}
