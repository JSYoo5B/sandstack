package identity

import (
	"fmt"
	"slices"
	"strings"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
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
	return s.withUserFederated(user), nil
}

func (s *Service) ListUserGroups(
	token, userID string, filter GroupFilter, limitText string,
) ([]domain.GroupRecord, ListPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return nil, ListPage{}, err
	}
	limit, err := parseListLimit(limitText)
	if err != nil {
		return nil, ListPage{}, err
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:list_groups_for_user",
		PathParams: map[string]string{"user_id": userID},
		Target:     s.userTarget(userID),
		Filters:    GroupFilter{Names: filter.Names}.values(),
	}); err != nil {
		return nil, ListPage{}, err
	}
	if _, found := s.resources.GetUser(userID); !found {
		return nil, ListPage{}, NotFoundError{Kind: "user", ID: userID}
	}
	groups := slices.DeleteFunc(s.resources.ListUserGroups(userID), func(group domain.GroupRecord) bool {
		return !GroupFilter{Names: filter.Names, Inexact: filter.Inexact}.matches(group)
	})
	active, err := s.activeMemberships(userID)
	if err != nil {
		return nil, ListPage{}, err
	}
	// The driver limits the direct and the expiring rows separately unless a
	// filter is left to the controller, then cuts their concatenation without
	// marking it truncated.
	page := ListPage{Limit: limit}
	if !hasDeferredFilters(filter.Inexact) {
		var direct, rows ListPage
		groups, direct = cutPage(groups, limit)
		_, rows = cutPage(s.resources.ListExpiringMemberships(userID), limit)
		active, _ = cutPage(active, limit)
		page.Truncated = direct.Truncated || rows.Truncated
	}
	for _, membership := range active {
		if group, found := s.resources.GetGroup(membership.groupID); found {
			group.MembershipExpiresAt = &membership.expiresAt
			groups = append(groups, group)
		}
	}
	groups, _ = cutPage(groups, limit)
	groups = slices.DeleteFunc(groups, func(group domain.GroupRecord) bool {
		return !matchDeferredFilters(filter.Inexact, groupAttributes(group)) ||
			(current.domain != nil && group.DomainID != current.domain.ID)
	})
	if groups == nil {
		groups = []domain.GroupRecord{}
	}
	return groups, page, nil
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
	setPassword := false
	for key, value := range normalizedKeys(body) {
		switch key {
		case "id", "extra", "password_expires_at":
		case "name":
			user.Name = pythontext.TrimSpace(value.(string))
		case "domain_id":
			user.DomainID, _ = value.(string)
		case "default_project_id":
			user.DefaultProjectID, _ = value.(string)
		case "enabled":
			user.Enabled = boolValue(value, true)
		case "password":
			setPassword = true
			if given, ok := value.(string); ok {
				password = &given
			}
		case "options":
			user.Options = updatedOptions(user.Options, value)
		case "federated":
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
	if err := s.requireDefaultProjectNotDomain(user.DefaultProjectID); err != nil {
		return domain.UserRecord{}, err
	}
	if user.ID, err = s.newResourceID(); err != nil {
		return domain.UserRecord{}, err
	}
	if setPassword {
		user.SetPassword(newStoredPassword(user.ID, password, now, false), now)
	}
	groups := federatedGroups(body["federated"])
	if err := s.validateUserFederatedReferences(groups); err != nil {
		return domain.UserRecord{}, err
	}
	if !s.resources.CreateUser(user) {
		return domain.UserRecord{}, ConflictError{Kind: "user", Details: fmt.Sprintf(
			"Duplicate entry found with name %s at domain ID %s", user.Name, user.DomainID)}
	}
	if err := s.createUserFederatedAssociations(user, groups); err != nil {
		return domain.UserRecord{}, err
	}
	created, _ := s.resources.GetUser(user.ID)
	return s.withUserFederated(created), nil
}

func (s *Service) UpdateUser(token, userID string, request map[string]any) (domain.UserRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return domain.UserRecord{}, err
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:update_user",
		PathParams: map[string]string{"user_id": userID},
		Target:     s.userTarget(userID),
		Body:       request,
	}); err != nil {
		return domain.UserRecord{}, err
	}
	user, found := s.resources.GetUser(userID)
	if !found {
		return domain.UserRecord{}, NotFoundError{Kind: "user", ID: userID}
	}
	body, _ := request["user"].(map[string]any)
	if id, present := body["id"]; present && id != nil && id != userID {
		return domain.UserRecord{}, ValidationError{Message: "Cannot change ID"}
	}
	if domainID, present := body["domain_id"]; present && domainID != user.DomainID {
		return domain.UserRecord{}, ValidationError{Message: "Cannot change Domain ID"}
	}
	if id, present := body["id"]; present && id != userID {
		return domain.UserRecord{}, ValidationError{Message: "Cannot change user ID"}
	}
	if projectID, ok := body["default_project_id"].(string); ok {
		if err := s.requireDefaultProjectNotDomain(projectID); err != nil {
			return domain.UserRecord{}, err
		}
	}
	groups := federatedGroups(body["federated"])
	if err := s.validateUserFederatedReferences(groups); err != nil {
		return domain.UserRecord{}, err
	}

	now := s.now()
	wasEnabled := user.Enabled
	revoke := false
	for key, value := range body {
		switch key {
		case "id", "domain_id", "extra", "password_expires_at", "federated":
		case "name":
			user.Name = pythontext.TrimSpace(value.(string))
		case "default_project_id":
			user.DefaultProjectID, _ = value.(string)
		case "enabled":
			if value != nil {
				user.Enabled = boolValue(value, true)
			}
		case "password":
			given, ok := value.(string)
			var password *string
			if ok {
				password, revoke = &given, true
			}
			user.SetPassword(newStoredPassword(user.ID, password, now, false), now)
		case "options":
			user.Options = updatedOptions(user.Options, value)
		default:
			if user.Extra == nil {
				user.Extra = domain.Attributes{}
			}
			user.Extra[key] = value
		}
	}
	if len(groups) != 0 {
		s.resources.DeleteUserFederatedAssociations(userID)
	}
	if !s.resources.UpdateUserWithFederatedName(user) {
		details := "Duplicate entry found with name " + user.Name
		if _, present := body["domain_id"]; present {
			details += " at domain ID " + user.DomainID
		}
		return domain.UserRecord{}, ConflictError{Kind: "user", Details: details}
	}
	stored, _ := s.resources.GetUser(userID)
	if err := s.createUserFederatedAssociations(stored, groups); err != nil {
		return domain.UserRecord{}, err
	}
	if revoke || wasEnabled != user.Enabled {
		s.store.RemoveUser(userID)
		s.emitRevocation(domain.RevocationEvent{UserID: &userID})
	}
	updated, _ := s.resources.GetUser(userID)
	return s.withUserFederated(updated), nil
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
	for _, assignment := range s.assignmentGraph().Direct(domain.AssignmentFilter{
		UserID: userID, System: true,
	}) {
		s.resources.RemoveAssignment(assignment)
	}
	s.store.RemoveUser(userID)
	s.purgeUserDelegations(userID)
	s.emitRevocation(domain.RevocationEvent{UserID: &userID})
	return nil
}

func (s *Service) RevokeUserTokens(token, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return err
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:revoke_tokens_for_user",
		PathParams: map[string]string{"user_id": userID},
		Target:     s.userTarget(userID),
	}); err != nil {
		return err
	}
	if _, found := s.resources.GetUser(userID); !found {
		return NotFoundError{Kind: "user", ID: userID}
	}
	s.store.RemoveUser(userID)
	s.emitRevocation(domain.RevocationEvent{UserID: &userID})
	return nil
}

func (s *Service) requireDefaultProjectNotDomain(projectID string) error {
	if projectID == "" {
		return nil
	}
	if project, found := s.resources.GetProject(projectID); found && project.IsDomain {
		return ValidationError{Message: "User's default project ID cannot be a domain ID: " + projectID}
	}
	return nil
}

func updatedOptions(current domain.Attributes, update any) domain.Attributes {
	options := current.Clone()
	if options == nil {
		options = domain.Attributes{}
	}
	values, _ := update.(map[string]any)
	for name, value := range values {
		if value == nil {
			delete(options, name)
			continue
		}
		options[name] = value
	}
	return options
}

func normalizedKeys(body map[string]any) map[string]any {
	normalized := make(map[string]any, len(body))
	for key, value := range body {
		normalized[strings.NewReplacer(":", "_", "-", "_").Replace(key)] = value
	}
	return normalized
}

func newStoredPassword(userID string, password *string, now time.Time, selfService bool) domain.Password {
	if password == nil {
		return domain.Password{CreatedAt: now, SelfService: selfService}
	}
	return newPassword(userID, *password, now, selfService)
}
