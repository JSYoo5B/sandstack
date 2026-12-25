package keymanager

import (
	"cmp"
	"errors"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/isotime"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

type dateCondition struct {
	operator string
	value    time.Time
}

type sortKey struct {
	compare    func(a, b domain.Secret) int
	descending bool
}

var listSecrets = action{
	operation: "Secret(s) retrieval", allowed: allow("secrets:get"),
	serve: func(c *call) error {
		query := webob.Query(c.r.URL.RawQuery)
		filters, ok := secretFilters(query)
		if !ok {
			return invalidQuery()
		}
		order, ok := parseSort(query.Get("sort"))
		if !ok {
			return invalidQuery()
		}
		var secrets []domain.Secret
		if strings.EqualFold(query.Get("acl_only"), "true") {
			secrets = c.service.SharedSecrets(c.caller.UserID)
		} else {
			secrets = c.service.Secrets(c.caller.ProjectID)
		}
		secrets = slices.DeleteFunc(secrets, func(secret domain.Secret) bool {
			return slices.ContainsFunc(filters, func(keep func(domain.Secret) bool) bool { return !keep(secret) })
		})
		slices.SortStableFunc(secrets, func(a, b domain.Secret) int {
			for _, key := range order {
				result := key.compare(a, b)
				if key.descending {
					result = -result
				}
				if result != 0 {
					return result
				}
			}
			return 0
		})
		return writePage(c, "secrets", "secrets", secrets, c.secretView)
	},
}

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/model/repositories.py#L588-L659
func secretFilters(query url.Values) ([]func(domain.Secret) bool, bool) {
	var filters []func(domain.Secret) bool
	for name, value := range map[string]func(domain.Secret) *string{
		"name": func(secret domain.Secret) *string { return secret.Name },
		"alg":  func(secret domain.Secret) *string { return secret.Algorithm },
		"mode": func(secret domain.Secret) *string { return secret.Mode },
	} {
		pattern := query.Get(name)
		if name == "name" {
			// Barbican unquotes the decoded name once more.
			pattern = pythontext.UnquotePlus(pattern)
		}
		if pattern != "" {
			characters := []rune(pattern)
			filters = append(filters, func(secret domain.Secret) bool { return matchesLike(characters, value(secret)) })
		}
	}
	if bits := parseBits(query.Get("bits")); bits > 0 {
		filters = append(filters, func(secret domain.Secret) bool {
			return secret.BitLength != nil && *secret.BitLength == bits
		})
	}
	if secretType := query.Get("secret_type"); secretType != "" {
		filters = append(filters, func(secret domain.Secret) bool { return secret.Type == secretType })
	}
	for name, value := range map[string]func(domain.Secret) *time.Time{
		"created":    func(secret domain.Secret) *time.Time { return &secret.CreatedAt },
		"updated":    func(secret domain.Secret) *time.Time { return &secret.UpdatedAt },
		"expiration": func(secret domain.Secret) *time.Time { return secret.Expiration },
	} {
		if query.Get(name) == "" {
			continue
		}
		conditions, ok := parseDateFilter(query.Get(name))
		if !ok {
			return nil, false
		}
		filters = append(filters, func(secret domain.Secret) bool {
			at := value(secret)
			return at != nil && !slices.ContainsFunc(conditions, func(condition dateCondition) bool {
				return !condition.holds(*at)
			})
		})
	}
	return filters, true
}

func parseBits(value string) int {
	number, ok := integers.Parse(value)
	if !ok || strings.HasPrefix(number, "-") {
		return 0
	}
	bits, err := strconv.Atoi(number)
	if err != nil {
		return math.MaxInt
	}
	return bits
}

func (d dateCondition) holds(at time.Time) bool {
	order := compareTimes(at, d.value)
	switch d.operator {
	case "gt":
		return order > 0
	case "gte":
		return order >= 0
	case "lt":
		return order < 0
	case "lte":
		return order <= 0
	default:
		return order == 0
	}
}

// parseDateFilter refuses two bounds on the same side, and an equality
// together with an inclusive bound.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/controllers/secrets.py#L354-L389
func parseDateFilter(filter string) ([]dateCondition, bool) {
	conflicts := map[string][]string{
		"gt": {"gt", "gte"}, "gte": {"gt", "gte", "eq"},
		"lt": {"lt", "lte"}, "lte": {"lt", "lte", "eq"},
		"eq": {"eq", "gte", "lte"},
	}
	var conditions []dateCondition
	for _, part := range strings.Split(filter, ",") {
		operator, value, found := strings.Cut(part, ":")
		if _, known := conflicts[operator]; !found || !known || operator == "eq" {
			operator, value = "eq", part
		}
		if slices.ContainsFunc(conditions, func(other dateCondition) bool {
			return slices.Contains(conflicts[operator], other.operator)
		}) {
			return nil, false
		}
		at, err := isotime.Parse(value)
		if errors.Is(err, isotime.ErrUTCOverflow) {
			// The filter never moves the time to UTC, so it stands for its year.
			at, err = isotime.Parse(value[:len("9999")])
		}
		if err != nil {
			return nil, false
		}
		conditions = append(conditions, dateCondition{operator: operator, value: at})
	}
	return conditions, true
}

var secretSortKeys = map[string]func(a, b domain.Secret) int{
	"algorithm":  func(a, b domain.Secret) int { return compareOptional(a.Algorithm, b.Algorithm, strings.Compare) },
	"bit_length": func(a, b domain.Secret) int { return compareOptional(a.BitLength, b.BitLength, cmp.Compare[int]) },
	"created":    func(a, b domain.Secret) int { return a.CreatedAt.Compare(b.CreatedAt) },
	"expiration": func(a, b domain.Secret) int { return compareOptional(a.Expiration, b.Expiration, time.Time.Compare) },
	"mode":       func(a, b domain.Secret) int { return compareOptional(a.Mode, b.Mode, strings.Compare) },
	"name":       func(a, b domain.Secret) int { return compareOptional(a.Name, b.Name, strings.Compare) },
	"secret_type": func(a, b domain.Secret) int {
		return strings.Compare(a.Type, b.Type)
	},
	"status":  func(domain.Secret, domain.Secret) int { return 0 },
	"updated": func(a, b domain.Secret) int { return a.UpdatedAt.Compare(b.UpdatedAt) },
}

// compareOptional puts absent values first, as MySQL and SQLite do.
func compareOptional[T any](a, b *T, compare func(a, b T) int) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	return compare(*a, *b)
}

func parseSort(value string) ([]sortKey, bool) {
	if value == "" {
		return nil, true
	}
	var keys []sortKey
	seen := map[string]bool{}
	for _, part := range strings.Split(value, ",") {
		name, direction, found := strings.Cut(part, ":")
		if !found {
			direction = "asc"
		}
		compare, known := secretSortKeys[name]
		if !known || seen[name] || (direction != "asc" && direction != "desc") {
			return nil, false
		}
		seen[name] = true
		keys = append(keys, sortKey{compare: compare, descending: direction == "desc"})
	}
	return keys, true
}

// matchesLike is SQL LIKE without regard to case: % stands for any text and _
// for one character. An absent value matches nothing.
func matchesLike(pattern []rune, value *string) bool {
	return value != nil && likeRunes(pattern, []rune(*value))
}

func likeRunes(pattern, value []rune) bool {
	next, mark := -1, 0
	p, v := 0, 0
	for v < len(value) {
		switch {
		case p < len(pattern) && pattern[p] == '%':
			next, mark = p+1, v
			p++
		case p < len(pattern) && (pattern[p] == '_' || unicode.ToLower(pattern[p]) == unicode.ToLower(value[v])):
			p++
			v++
		case next >= 0:
			mark++
			p, v = next, mark
		default:
			return false
		}
	}
	for p < len(pattern) && pattern[p] == '%' {
		p++
	}
	return p == len(pattern)
}
