package dns

import (
	"regexp"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

// BlacklistSortKeys are the sort keys of a blacklist list.
var BlacklistSortKeys = []string{"created_at", "id", "updated_at", "pattern"}

func (s *Service) CreateBlacklist(caller Caller, body any) (domain.Blacklist, error) {
	blacklist := &domain.Blacklist{}
	if err := parseBlacklist(body, blacklist); err != nil {
		return domain.Blacklist{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(caller, "create_blacklist", nil); err != nil {
		return domain.Blacklist{}, err
	}
	if nameTaken(s.blacklists, "", blacklist.Pattern, blacklistPattern) {
		return domain.Blacklist{}, errDuplicateBlacklist
	}
	blacklist.ID, blacklist.CreatedAt = s.newID(), s.timestamp()
	s.blacklists[blacklist.ID] = blacklist
	return *blacklist, nil
}

var errDuplicateBlacklist = &Error{Kind: KindDuplicateBlacklist, Message: "Duplicate Blacklist"}

func blacklistPattern(blacklist *domain.Blacklist) (string, string) {
	return blacklist.ID, blacklist.Pattern
}

func (s *Service) ListBlacklists(caller Caller, query ListQuery) (Page[domain.Blacklist], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return list(s, caller, "find_blacklists", s.blacklists, query, blacklistColumn)
}

func (s *Service) GetBlacklist(caller Caller, id string) (domain.Blacklist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	blacklist, err := find(s, caller, "get_blacklist", s.blacklists, id, errBlacklistNotFound)
	if err != nil {
		return domain.Blacklist{}, err
	}
	return *blacklist, nil
}

func (s *Service) UpdateBlacklist(caller Caller, id string, body any) (domain.Blacklist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := find(s, caller, "get_blacklist", s.blacklists, id, errBlacklistNotFound)
	if err != nil {
		return domain.Blacklist{}, err
	}
	blacklist := *stored
	if err := parseBlacklist(body, &blacklist); err != nil {
		return domain.Blacklist{}, err
	}
	if err := s.check(caller, "update_blacklist", nil); err != nil {
		return domain.Blacklist{}, err
	}
	if nameTaken(s.blacklists, blacklist.ID, blacklist.Pattern, blacklistPattern) {
		return domain.Blacklist{}, errDuplicateBlacklist
	}
	now := s.timestamp()
	blacklist.UpdatedAt = &now
	*stored = blacklist
	return blacklist, nil
}

func (s *Service) DeleteBlacklist(caller Caller, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	blacklist, err := find(s, caller, "delete_blacklist", s.blacklists, id, errBlacklistNotFound)
	if err != nil {
		return err
	}
	delete(s.blacklists, blacklist.ID)
	return nil
}

// parseBlacklist requires a regular expression in both properties, as
// Designate declares them with the same field type.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/objects/blacklist.py
func parseBlacklist(body any, blacklist *domain.Blacklist) error {
	object, err := requireObject(body)
	if err != nil {
		return err
	}
	err = parseMembers(object, map[string]member{
		"id": {current: optionalName(blacklist.ID)},
		"pattern": {writable: true, set: func(value any) error {
			pattern, err := requireText("pattern", value, 255)
			if err != nil {
				return err
			}
			blacklist.Pattern = pattern
			return checkExpression(pattern)
		}},
		"description": {writable: true, set: func(value any) (err error) {
			blacklist.Description, err = readText("description", value, maxDescription)
			if err != nil || blacklist.Description == nil {
				return err
			}
			return checkExpression(*blacklist.Description)
		}},
		"created_at": {current: stamp(blacklist.CreatedAt)},
		"updated_at": {current: stamp(blacklist.UpdatedAt)},
	}, "blacklist")
	if err == nil && blacklist.Pattern == "" {
		return invalidObject(missing("pattern", []string{"pattern"}, "records", 0))
	}
	return err
}

func checkExpression(text string) error {
	if _, err := compilePattern(text); text == "" || err != nil {
		return valueError("%s is not a valid regular expression", text)
	}
	return nil
}

// compilePattern reads a Python expression. Go has no lookaround and no
// backreferences.
func compilePattern(text string) (*regexp.Regexp, error) {
	return regexp.Compile(strings.ReplaceAll(text, `\Z`, `\z`))
}

func blacklistColumn(blacklist *domain.Blacklist, name string) any {
	switch name {
	case "id":
		return blacklist.ID
	case "created_at":
		return blacklist.CreatedAt
	case "updated_at":
		return optionalTime(blacklist.UpdatedAt)
	case "pattern":
		return blacklist.Pattern
	default:
		return nil
	}
}
