package identity

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/JSYoo5B/sandstack/internal/platform/isotime"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

type GroupFilter struct {
	DomainIDs []string
	Names     []string
	Inexact   []ListFilter
}

func (f GroupFilter) unfiltered() bool {
	return len(f.DomainIDs)+len(f.Names)+len(f.Inexact) == 0
}

type GroupUserFilter struct {
	DomainIDs         []string
	Enabled           []string
	Names             []string
	PasswordExpiresAt []string
	Inexact           []ListFilter
}

type MembershipNotFoundError struct {
	GroupID string
	UserID  string
}

func (e MembershipNotFoundError) Error() string {
	return "User '" + e.UserID + "' not found in group '" + e.GroupID + "'"
}

func (e MembershipNotFoundError) Is(target error) bool {
	return target == ErrNotFound
}

const (
	timestampFormatMessage = "Timestamp not in expected format. The server could not comply with the request " +
		"since it is either malformed or otherwise incorrect. The client is assumed to be in error."
	invalidOperatorMessage = "The given operator %s is not valid. It must be one of the following: " +
		"'eq', 'neq', 'lt', 'lte', 'gt', or 'gte'."
)

func (s *Service) ListGroups(
	token string, filter GroupFilter, paging PageRequest,
) ([]domain.GroupRecord, ListPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return nil, ListPage{}, err
	}
	request := PolicyRequest{Action: "identity:list_groups", Filters: filter.values()}
	if current.domain != nil {
		request.Target = map[string]any{"group": map[string]any{"domain_id": current.domain.ID}}
	}
	if err := s.enforce(current, request); err != nil {
		return nil, ListPage{}, err
	}
	limit, err := parseDriverListLimit(paging.Limit, !filter.unfiltered())
	if err != nil {
		return nil, ListPage{}, err
	}
	if paging.Marker != "" {
		if _, found := s.resources.GetGroup(paging.Marker); !found {
			return nil, ListPage{}, MarkerNotFoundError{Marker: paging.Marker}
		}
	}
	groups := slices.DeleteFunc(s.resources.ListGroups(), func(group domain.GroupRecord) bool {
		return !filter.matches(group)
	})
	var page ListPage
	if limit != nil && *limit >= 0 && filter.unfiltered() {
		// Without filters Keystone reads one group past the page, so only a
		// page with a successor is truncated.
		// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/driver_hints.py#L25-L66
		size := *limit + 1
		groups, _ = driverPage(groups, groupID, paging.Marker, &size)
		groups, page = cutPage(groups, limit)
	} else {
		groups, page = driverPage(groups, groupID, paging.Marker, limit)
	}
	groups = slices.DeleteFunc(groups, func(group domain.GroupRecord) bool {
		return !matchDeferredFilters(filter.Inexact, groupAttributes(group)) ||
			(current.domain != nil && group.DomainID != current.domain.ID)
	})
	if groups == nil {
		groups = []domain.GroupRecord{}
	}
	return groups, page, nil
}

func (s *Service) CreateGroup(token string, request map[string]any) (domain.GroupRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return domain.GroupRecord{}, err
	}
	body, _ := request["group"].(map[string]any)
	if err := s.enforce(current, PolicyRequest{
		Action: "identity:create_group",
		Target: map[string]any{"group": body},
		Body:   request,
	}); err != nil {
		return domain.GroupRecord{}, err
	}

	description := ""
	group := domain.GroupRecord{Description: &description, Extra: domain.Attributes{}}
	for key, value := range body {
		key = strings.NewReplacer(":", "_", "-", "_").Replace(key)
		switch key {
		case "id":
		case "name":
			group.Name = pythontext.TrimSpace(value.(string))
		case "domain_id":
			group.DomainID, _ = value.(string)
		case "description":
			group.Description = nil
			if given, ok := value.(string); ok {
				group.Description = &given
			}
		default:
			group.Extra[key] = value
		}
	}
	if group.DomainID == "" {
		group.DomainID = DefaultDomainID
		if current.domain != nil {
			group.DomainID = current.domain.ID
		}
	}
	if _, found := s.resources.GetDomain(group.DomainID); !found {
		return domain.GroupRecord{}, NotFoundError{Kind: "domain", ID: group.DomainID}
	}
	if group.ID, err = s.newResourceID(); err != nil {
		return domain.GroupRecord{}, err
	}
	if !s.resources.CreateGroup(group) {
		return domain.GroupRecord{}, duplicateGroup(group, true)
	}
	created, _ := s.resources.GetGroup(group.ID)
	return created, nil
}

func (s *Service) GetGroup(token, groupID string) (domain.GroupRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return domain.GroupRecord{}, err
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:get_group",
		PathParams: map[string]string{"group_id": groupID},
		Target:     s.groupTarget(groupID),
	}); err != nil {
		return domain.GroupRecord{}, err
	}
	group, found := s.resources.GetGroup(groupID)
	if !found {
		return domain.GroupRecord{}, NotFoundError{Kind: "group", ID: groupID}
	}
	return group, nil
}

func (s *Service) UpdateGroup(token, groupID string, request map[string]any) (domain.GroupRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return domain.GroupRecord{}, err
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:update_group",
		PathParams: map[string]string{"group_id": groupID},
		Target:     s.groupTarget(groupID),
		Body:       request,
	}); err != nil {
		return domain.GroupRecord{}, err
	}
	body, _ := request["group"].(map[string]any)
	if id, present := body["id"]; present && id != nil && id != groupID {
		return domain.GroupRecord{}, ValidationError{Message: "Cannot change ID"}
	}
	group, found := s.resources.GetGroup(groupID)
	if !found {
		return domain.GroupRecord{}, NotFoundError{Kind: "group", ID: groupID}
	}
	if domainID, present := body["domain_id"]; present && domainID != group.DomainID {
		return domain.GroupRecord{}, ValidationError{Message: "Cannot change Domain ID"}
	}
	if group.Extra == nil {
		group.Extra = domain.Attributes{}
	}
	for key, value := range body {
		switch key {
		case "id", "domain_id":
		case "name":
			group.Name = pythontext.TrimSpace(value.(string))
		case "description":
			group.Description = nil
			if given, ok := value.(string); ok {
				group.Description = &given
			}
		default:
			group.Extra[key] = value
		}
	}
	if !s.resources.UpdateGroup(group) {
		_, domainGiven := body["domain_id"]
		return domain.GroupRecord{}, duplicateGroup(group, domainGiven)
	}
	updated, _ := s.resources.GetGroup(groupID)
	return updated, nil
}

func (s *Service) DeleteGroup(token, groupID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return err
	}
	group, found := s.resources.GetGroup(groupID)
	if !found {
		return NotFoundError{Kind: "group", ID: groupID}
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:delete_group",
		PathParams: map[string]string{"group_id": groupID},
		Target:     map[string]any{"group": GroupTarget(group)},
	}); err != nil {
		return err
	}
	graph := s.assignmentGraph()
	granted := len(graph.Direct(domain.AssignmentFilter{GroupID: groupID})) > 0
	members := s.resources.ListGroupMembers(groupID)
	for _, assignment := range graph.Direct(domain.AssignmentFilter{GroupID: groupID, System: true}) {
		s.resources.RemoveAssignment(assignment)
	}
	s.resources.DeleteGroup(groupID)
	if granted {
		for _, member := range members {
			s.store.RemoveUser(member.ID)
			s.emitRevocation(domain.RevocationEvent{UserID: &member.ID})
		}
	}
	return nil
}

func (s *Service) ListGroupUsers(
	token, groupID string, filter GroupUserFilter, limitText string,
) ([]domain.UserRecord, ListPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return nil, ListPage{}, err
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:list_users_in_group",
		PathParams: map[string]string{"group_id": groupID},
		Target:     s.groupTarget(groupID),
		Filters:    filter.values(),
	}); err != nil {
		return nil, ListPage{}, err
	}
	limit, err := parseListLimit(limitText)
	if err != nil {
		return nil, ListPage{}, err
	}
	expiries, err := passwordExpiryFilters(filter.PasswordExpiresAt)
	if err != nil {
		return nil, ListPage{}, err
	}
	if _, found := s.resources.GetGroup(groupID); !found {
		return nil, ListPage{}, NotFoundError{Kind: "group", ID: groupID}
	}
	users := slices.DeleteFunc(s.resources.ListGroupMembers(groupID), func(user domain.UserRecord) bool {
		return !filter.matches(user, expiries)
	})
	page := ListPage{Limit: limit}
	deferred := hasDeferredFilters(filter.Inexact)
	if !deferred {
		users, page = cutPage(users, limit)
	}
	users = slices.DeleteFunc(users, func(user domain.UserRecord) bool {
		return current.domain != nil && user.DomainID != current.domain.ID
	})
	if users, err = filterByController(users, deferredFilters(filter.Inexact), userListAttributes); err != nil {
		return nil, ListPage{}, err
	}
	if deferred {
		users, page = cutPage(users, limit)
	}
	if users == nil {
		users = []domain.UserRecord{}
	}
	return users, page, nil
}

func (s *Service) CheckGroupMember(token, groupID, userID string) error {
	return s.changeMembership(token, "identity:check_user_in_group", groupID, userID,
		func(member bool) error {
			if !member {
				active, err := s.activeMemberships(userID)
				if err != nil {
					return err
				}
				member = slices.ContainsFunc(active, func(m activeMembership) bool { return m.groupID == groupID })
			}
			if !member {
				return MembershipNotFoundError{GroupID: groupID, UserID: userID}
			}
			return nil
		})
}

func (s *Service) AddGroupMember(token, groupID, userID string) error {
	return s.changeMembership(token, "identity:add_user_to_group", groupID, userID,
		func(member bool) error {
			if !member {
				s.resources.AddGroupMember(groupID, userID)
			}
			return nil
		})
}

func (s *Service) RemoveGroupMember(token, groupID, userID string) error {
	return s.changeMembership(token, "identity:remove_user_from_group", groupID, userID,
		func(member bool) error {
			if !member {
				return MembershipNotFoundError{GroupID: groupID, UserID: userID}
			}
			s.resources.RemoveGroupMember(groupID, userID)
			s.store.RemoveUser(userID)
			s.emitRevocation(domain.RevocationEvent{UserID: &userID})
			return nil
		})
}

func (s *Service) changeMembership(
	token, action, groupID, userID string, apply func(member bool) error,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return err
	}
	target := map[string]any{}
	group, groupFound := s.resources.GetGroup(groupID)
	if groupFound {
		target["group"] = GroupTarget(group)
	}
	user, userFound := s.resources.GetUser(userID)
	if userFound {
		target["user"] = UserTarget(user)
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     action,
		PathParams: map[string]string{"group_id": groupID, "user_id": userID},
		Target:     target,
	}); err != nil {
		return err
	}
	if !groupFound {
		return NotFoundError{Kind: "group", ID: groupID}
	}
	if !userFound {
		return NotFoundError{Kind: "user", ID: userID}
	}
	return apply(s.resources.IsGroupMember(groupID, userID))
}

func (s *Service) groupTarget(groupID string) map[string]any {
	group, found := s.resources.GetGroup(groupID)
	if !found {
		return map[string]any{}
	}
	return map[string]any{"group": GroupTarget(group)}
}

func duplicateGroup(group domain.GroupRecord, domainGiven bool) ConflictError {
	details := "Duplicate entry found with name " + group.Name
	if domainGiven {
		details += " at domain ID " + group.DomainID
	}
	return ConflictError{Kind: "group", Details: details}
}

func (f GroupFilter) values() map[string]string {
	values := map[string]string{}
	if len(f.DomainIDs) > 0 {
		values["domain_id"] = f.DomainIDs[0]
	}
	if len(f.Names) > 0 {
		values["name"] = f.Names[0]
	}
	return values
}

func (f GroupFilter) matches(group domain.GroupRecord) bool {
	for _, domainID := range f.DomainIDs {
		if domainID != group.DomainID {
			return false
		}
	}
	for _, name := range f.Names {
		if name != group.Name {
			return false
		}
	}
	return matchStoredFilters(f.Inexact, groupAttributes(group), directoryColumnLengths)
}

func groupAttributes(group domain.GroupRecord) map[string]any {
	return directoryAttributes(group.Name, group.DomainID)
}

func directoryAttributes(name, domainID string) map[string]any {
	return map[string]any{"name": name, "domain_id": domainID}
}

func (f GroupUserFilter) values() map[string]string {
	values := map[string]string{}
	for key, given := range map[string][]string{
		"domain_id": f.DomainIDs, "enabled": f.Enabled, "name": f.Names, "password_expires_at": f.PasswordExpiresAt,
	} {
		if len(given) > 0 {
			values[key] = given[0]
		}
	}
	return values
}

func (f GroupUserFilter) matches(user domain.UserRecord, expiries []passwordExpiryFilter) bool {
	for _, domainID := range f.DomainIDs {
		if domainID != user.DomainID {
			return false
		}
	}
	for _, name := range f.Names {
		if name != user.Name {
			return false
		}
	}
	for _, enabled := range f.Enabled {
		if falseString(enabled) == user.Enabled {
			return false
		}
	}
	for _, expiry := range expiries {
		if !slices.ContainsFunc(user.Passwords, expiry.matches) {
			return false
		}
	}
	return matchStoredFilters(f.Inexact, userListAttributes(user), directoryColumnLengths)
}

type passwordExpiryFilter struct {
	compare func(int) bool
	at      time.Time
}

func (f passwordExpiryFilter) matches(password domain.Password) bool {
	return password.ExpiresAt != nil && f.compare(password.ExpiresAt.Compare(f.at))
}

var passwordExpiryOperators = map[string]func(int) bool{
	"lt":  func(c int) bool { return c < 0 },
	"lte": func(c int) bool { return c <= 0 },
	"gt":  func(c int) bool { return c > 0 },
	"gte": func(c int) bool { return c >= 0 },
	"eq":  func(c int) bool { return c == 0 },
	"neq": func(c int) bool { return c != 0 },
}

// passwordExpiryFilters reads the timestamp before it looks up the operator.
// A time whose UTC form leaves the supported years fails only when the
// column type normalizes it.
//
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/identity/core.py#L1218-L1262
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/sql/core.py#L158-L175
func passwordExpiryFilters(values []string) ([]passwordExpiryFilter, error) {
	filters := make([]passwordExpiryFilter, 0, len(values))
	for _, value := range values {
		operator, timestamp := "eq", value
		if strings.Contains(value[min(2, len(value)):min(4, len(value))], ":") {
			operator, timestamp, _ = strings.Cut(value, ":")
		}
		at, err := isotime.Parse(timestamp)
		overflow := errors.Is(err, isotime.ErrUTCOverflow)
		if err != nil && !overflow {
			return nil, ValidationError{Message: timestampFormatMessage}
		}
		compare, known := passwordExpiryOperators[operator]
		if !known {
			return nil, ValidationError{Message: fmt.Sprintf(invalidOperatorMessage, operator)}
		}
		if overflow {
			return nil, ErrUnexpected
		}
		filters = append(filters, passwordExpiryFilter{compare: compare, at: at})
	}
	return filters, nil
}

func groupID(group domain.GroupRecord) string { return group.ID }
