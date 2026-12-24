package identity

import (
	"encoding/json"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// The first name or federation hint selects the native manager's branch.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/core.py#L1262-L1278
func userFederatedListBranch(filters []ListFilter) string {
	for _, filter := range filters {
		if federatedUserFilter(filter.Name) {
			return "shadow"
		}
		if filter.Name == "name" {
			return "combined"
		}
	}
	return ""
}

func federatedUserFilter(name string) bool {
	return name == "idp_id" || name == "protocol_id" || name == "unique_id"
}

func (s *Service) listUsersWithFederated(
	request UserListRequest, filters []ListFilter, branch, domainID string,
) (UserPage, error) {
	// Password timestamp/operator errors are translated before branch selection.
	for _, filter := range filters {
		if filter.Name == "password_expires_at" {
			if _, err := passwordExpiryMatcher(filter.Value); err != nil {
				return UserPage{}, err
			}
		}
	}
	users, remaining, truncated := s.shadowUserList(filters, request.Limit)
	if branch == "combined" {
		// Shadow consumes copied hints. Only the local driver's original hints
		// and truncation flag reach the controller after concatenation.
		local, localRemaining, localTruncated, err := s.localFederatedUserList(request, filters)
		if err != nil {
			return UserPage{}, err
		}
		users = append(local, users...)
		remaining, truncated = localRemaining, localTruncated
	}
	users, err := filterUserController(users, remaining)
	if err != nil {
		return UserPage{}, err
	}
	if domainID != "" {
		users = slices.DeleteFunc(users, func(user domain.UserRecord) bool { return user.DomainID != domainID })
	}
	if !truncated && request.Limit != nil && len(users) > *request.Limit {
		users, truncated = users[:*request.Limit], true
	}
	if users == nil {
		users = []domain.UserRecord{}
	}
	return UserPage{Users: users, Limit: request.Limit, Truncated: truncated}, nil
}

// Shadow SQL filters/limits joined association rows before ORM user dedup.
// It does not apply a marker or sort, and treats federation suffixes as equals.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/shadow_backends/sql.py#L79-L127
func (s *Service) shadowUserList(filters []ListFilter, limit *int) ([]domain.UserRecord, []ListFilter, bool) {
	var federation, ordinary []ListFilter
	var displayName *string
	for _, filter := range filters {
		if federatedUserFilter(filter.Name) {
			federation = append(federation, filter)
		} else if filter.Name == "name" && displayName == nil {
			value := filter.Value
			displayName = &value
		} else {
			ordinary = append(ordinary, filter)
		}
	}
	// Shadow lacks the local driver's password-expiry SQL join. The manager
	// still translates this hint, but its callable comparator remains pending.
	storage, remaining := splitUserStorageFilters(ordinary, false)
	var rows []domain.UserRecord
	for _, association := range s.resources.ListFederatedAssociations() {
		if displayName != nil && association.DisplayName != *displayName {
			continue
		}
		matches := true
		for _, filter := range federation {
			var value string
			switch filter.Name {
			case "idp_id":
				value = association.IdentityProviderID
			case "protocol_id":
				value = association.ProtocolID
			case "unique_id":
				value = association.UniqueID
			}
			matches = matches && value == filter.Value
		}
		user, found := s.resources.GetUser(association.UserID)
		if matches && found && userMatchesStorage(user, storage) {
			user.Federated = nil
			rows = append(rows, user)
		}
	}
	truncated := limit != nil && len(remaining) == 0 && len(rows) > *limit
	if truncated {
		rows = rows[:*limit]
	}
	users := []domain.UserRecord{}
	seen := map[string]bool{}
	for _, user := range rows {
		if !seen[user.ID] {
			users = append(users, user)
			seen[user.ID] = true
		}
	}
	return users, remaining, truncated
}

func (s *Service) localFederatedUserList(
	request UserListRequest, filters []ListFilter,
) ([]domain.UserRecord, []ListFilter, bool, error) {
	storage, remaining := splitUserStorageFilters(filters, true)
	users := s.resources.ListUsers()
	if request.Limit != nil || request.Marker != "" {
		slices.SortStableFunc(users, func(a, b domain.UserRecord) int { return strings.Compare(a.ID, b.ID) })
	}
	if request.Marker != "" {
		if _, found := s.resources.GetUser(request.Marker); !found {
			return nil, nil, false, MarkerNotFoundError{Marker: request.Marker}
		}
		users = slices.DeleteFunc(users, func(user domain.UserRecord) bool { return user.ID <= request.Marker })
	}
	users = slices.DeleteFunc(users, func(user domain.UserRecord) bool { return !userMatchesStorage(user, storage) })
	for i := range users {
		users[i].Federated = nil
	}
	if slices.ContainsFunc(filters, func(filter ListFilter) bool { return filter.Name == "name" }) {
		users = slices.DeleteFunc(users, func(user domain.UserRecord) bool { return user.Shadow })
	}
	truncated := false
	if request.Limit != nil {
		// The native +1 decorator runs only when hints initially contain no
		// filters. Name-first requests instead flag an exactly full SQL page.
		truncated = len(users) > *request.Limit || (len(filters) > 0 && len(users) == *request.Limit)
		if len(users) > *request.Limit && (*request.Limit > 0 || len(filters) == 0) {
			users = users[:*request.Limit]
		}
	}
	return users, remaining, truncated, nil
}

func splitUserStorageFilters(filters []ListFilter, passwordExpiry bool) (storage, remaining []ListFilter) {
	for _, filter := range filters {
		if (passwordExpiry && filter.Name == "password_expires_at") || (!federatedUserFilter(filter.Name) &&
			(filter.Name == "name" || filter.Name == "domain_id" || filter.Name == "enabled") && filter.storageSatisfies()) {
			storage = append(storage, filter)
		} else {
			remaining = append(remaining, filter)
		}
	}
	return storage, remaining
}

func userMatchesStorage(user domain.UserRecord, filters []ListFilter) bool {
	for _, filter := range filters {
		if filter.Name == "password_expires_at" {
			matches, _ := passwordExpiryMatcher(filter.Value)
			if !matches(user) {
				return false
			}
		} else if filter.Name == "enabled" && filter.Comparator != comparatorEquals {
			// Boolean SQL LIKE behavior differs by backend; this is the same
			// empty-result memory profile as other federation list operations.
			return false
		} else if !userAttributeMatcher(filter)(user) {
			return false
		}
	}
	return true
}

func filterUserController(users []domain.UserRecord, filters []ListFilter) ([]domain.UserRecord, error) {
	for _, filter := range filters {
		if filter.Name == "password_expires_at" {
			// The translated value is a datetime and comparator is callable.
			// Native case-insensitive filtering calls datetime.lower(); a
			// case-sensitive unknown comparator instead leaves rows unchanged.
			if len(users) > 0 && !filter.CaseSensitive {
				return nil, ErrUnexpected
			}
			continue
		}
		if len(users) > 0 && filter.Name == "enabled" && filter.Comparator != comparatorEquals {
			if !filter.CaseSensitive || filter.Comparator == "startswith" || filter.Comparator == "endswith" {
				return nil, ErrUnexpected
			}
			if filter.Comparator == "contains" {
				return nil, ValidationError{Message: "argument of type 'bool' is not iterable"}
			}
		}
		users = slices.DeleteFunc(users, func(user domain.UserRecord) bool {
			return !federatedUserFilter(filter.Name) && !userAttributeMatcher(filter)(user)
		})
		if federatedUserFilter(filter.Name) {
			kept := make([]domain.UserRecord, 0, len(users))
			for _, user := range users {
				// Native user dictionaries expand custom extras. A remaining
				// federation hint can match an extra with the same name.
				value, present := user.Extra[filter.Name]
				matched, err := matchUserControllerExtra(filter, value, present)
				if err != nil {
					return nil, err
				}
				if matched {
					kept = append(kept, user)
				}
			}
			users = kept
		}
	}
	return users, nil
}

func matchUserControllerExtra(filter ListFilter, value any, present bool) (bool, error) {
	if !present {
		return false, nil
	}
	if filter.Comparator == comparatorEquals {
		if flag, ok := value.(bool); ok {
			return flag == attrAsBoolean(pythontext.TrimSpace(filter.Value)), nil
		}
		text, ok := value.(string)
		return ok && text == filter.Value, nil
	}
	want := filter.Value
	if !filter.CaseSensitive {
		text, ok := value.(string)
		if !ok {
			return false, ErrUnexpected
		}
		value, want = strings.ToLower(text), strings.ToLower(want)
	}
	switch filter.Comparator {
	case "contains":
		switch actual := value.(type) {
		case string:
			return strings.Contains(actual, want), nil
		case []any:
			return slices.ContainsFunc(actual, func(item any) bool { text, ok := item.(string); return ok && text == want }), nil
		case map[string]any:
			_, exists := actual[want]
			return exists, nil
		default:
			kind := "NoneType"
			switch value.(type) {
			case bool:
				kind = "bool"
			case json.Number:
				kind = "int"
				if strings.ContainsAny(string(value.(json.Number)), ".eE") {
					kind = "float"
				}
			}
			return false, ValidationError{Message: "argument of type '" + kind + "' is not iterable"}
		}
	case "startswith", "endswith":
		text, ok := value.(string)
		if !ok {
			return false, ErrUnexpected
		}
		if filter.Comparator == "startswith" {
			return strings.HasPrefix(text, want), nil
		}
		return strings.HasSuffix(text, want), nil
	default:
		return true, nil
	}
}
