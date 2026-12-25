package identity

import (
	"regexp"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const MaxListLimit = 1000

type ListFilter struct {
	Name          string
	Value         string
	Comparator    string
	CaseSensitive bool
}

type UserListRequest struct {
	Filters       []ListFilter
	PolicyFilters map[string]string
	Limit         *int
	Marker        string
}

type UserPage struct {
	Users     []domain.UserRecord
	Limit     *int
	Truncated bool
}

type MarkerNotFoundError struct {
	Marker string
}

func (e MarkerNotFoundError) Error() string {
	return "Marker " + e.Marker + " could not be found."
}

func (e MarkerNotFoundError) Is(target error) bool {
	return target == ErrNotFound
}

func (s *Service) ListUsers(token string, request UserListRequest) (UserPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return UserPage{}, err
	}
	if err := s.enforce(current, PolicyRequest{
		Action:       "identity:list_users",
		Filters:      request.PolicyFilters,
		DomainTarget: true,
	}); err != nil {
		return UserPage{}, err
	}
	filters := slices.Clone(request.Filters)
	if current.domain != nil && !slices.ContainsFunc(filters, func(filter ListFilter) bool {
		return filter.Name == "domain_id" && filter.Comparator == "equals"
	}) {
		filters = append(filters, ListFilter{Name: "domain_id", Value: current.domain.ID, Comparator: "equals"})
	}
	if request.Limit != nil && *request.Limit < 0 &&
		(*request.Limit != -1 || len(filters) > 0) {
		return UserPage{}, ErrUnexpected
	}
	if branch := userFederatedListBranch(filters); branch != "" {
		domainID := ""
		if current.domain != nil {
			domainID = current.domain.ID
		}
		return s.listUsersWithFederated(request, filters, branch, domainID)
	}
	var matchers []func(domain.UserRecord) bool
	var deferred []ListFilter
	for _, filter := range filters {
		switch filter.Name {
		case "idp_id", "protocol_id", "unique_id":
			return UserPage{Users: []domain.UserRecord{}}, nil
		case "password_expires_at":
			matcher, err := passwordExpiryMatcher(filter.Value)
			if err != nil {
				return UserPage{}, err
			}
			matchers = append(matchers, matcher)
		default:
			if filter.storageSatisfies() {
				matchers = append(matchers, userAttributeMatcher(filter))
			} else {
				deferred = append(deferred, filter)
			}
		}
	}
	page := UserPage{Limit: request.Limit}
	users := s.resources.ListUsers()
	if request.Limit != nil || request.Marker != "" {
		slices.SortStableFunc(users, func(a, b domain.UserRecord) int { return strings.Compare(a.ID, b.ID) })
	}
	if request.Marker != "" {
		if _, found := s.resources.GetUser(request.Marker); !found {
			return UserPage{}, MarkerNotFoundError{Marker: request.Marker}
		}
		users = slices.DeleteFunc(users, func(user domain.UserRecord) bool { return user.ID <= request.Marker })
	}
	users = slices.DeleteFunc(users, func(user domain.UserRecord) bool {
		return slices.ContainsFunc(matchers, func(matches func(domain.UserRecord) bool) bool { return !matches(user) })
	})
	if request.Limit != nil && *request.Limit < 0 {
		users = users[:min(len(users), MaxListLimit)]
		users = users[:max(len(users)-1, 0)]
		page.Truncated = true
	} else if request.Limit != nil {
		limit := *request.Limit
		if len(filters) == 0 {
			page.Truncated = len(users) > limit
		} else {
			page.Truncated = len(users) >= limit
		}
		if len(users) > limit && (limit > 0 || len(filters) == 0) {
			users = users[:limit]
		}
	}
	// The driver has cut the page before Keystone applies the caller's domain
	// and the case-sensitive filters.
	// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/api/users.py#L321-L337
	users = slices.DeleteFunc(users, func(user domain.UserRecord) bool {
		return current.domain != nil && user.DomainID != current.domain.ID
	})
	if users, err = filterByController(users, deferred, userListAttributes); err != nil {
		return UserPage{}, err
	}
	if users == nil {
		users = []domain.UserRecord{}
	}
	page.Users = users
	return page, nil
}

func userListAttributes(user domain.UserRecord) map[string]any {
	return map[string]any{"name": user.Name, "domain_id": user.DomainID, "enabled": user.Enabled}
}

func userAttributeMatcher(filter ListFilter) func(domain.UserRecord) bool {
	value := func(user domain.UserRecord) (string, bool) {
		switch filter.Name {
		case "name":
			return user.Name, true
		case "domain_id":
			return user.DomainID, true
		}
		return "", false
	}
	if filter.Comparator == "equals" {
		if filter.Name == "enabled" {
			want := attrAsBoolean(filter.Value)
			return func(user domain.UserRecord) bool { return user.Enabled == want }
		}
		return func(user domain.UserRecord) bool {
			actual, ok := value(user)
			return ok && actual == filter.Value
		}
	}
	if !slices.Contains([]string{"contains", "startswith", "endswith"}, filter.Comparator) {
		return func(domain.UserRecord) bool { return true }
	}
	if filter.CaseSensitive {
		return func(user domain.UserRecord) bool {
			actual, ok := value(user)
			if !ok {
				return true
			}
			switch filter.Comparator {
			case "contains":
				return strings.Contains(actual, filter.Value)
			case "startswith":
				return strings.HasPrefix(actual, filter.Value)
			}
			return strings.HasSuffix(actual, filter.Value)
		}
	}
	pattern := likePattern(filter.Value)
	switch filter.Comparator {
	case "contains":
		pattern = ".*" + pattern + ".*"
	case "startswith":
		pattern += ".*"
	case "endswith":
		pattern = ".*" + pattern
	}
	like := regexp.MustCompile("(?is)^" + pattern + "$")
	return func(user domain.UserRecord) bool {
		actual, ok := value(user)
		return ok && like.MatchString(actual)
	}
}

func likePattern(value string) string {
	var pattern strings.Builder
	escaped := false
	for _, r := range value {
		switch {
		case escaped:
			pattern.WriteString(regexp.QuoteMeta(string(r)))
			escaped = false
		case r == '\\':
			escaped = true
		case r == '%':
			pattern.WriteString(".*")
		case r == '_':
			pattern.WriteString(".")
		default:
			pattern.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	if escaped {
		pattern.WriteString(regexp.QuoteMeta(`\`))
	}
	return pattern.String()
}

func attrAsBoolean(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "0", "f", "false", "n", "no", "off":
		return false
	}
	return true
}

func passwordExpiryMatcher(value string) (func(domain.UserRecord) bool, error) {
	filters, err := passwordExpiryFilters([]string{value})
	if err != nil {
		return nil, err
	}
	return func(user domain.UserRecord) bool {
		return slices.ContainsFunc(user.Passwords, filters[0].matches)
	}, nil
}
