package dns

import (
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

// TLDSortKeys are the sort keys of a TLD list.
var TLDSortKeys = []string{"created_at", "id", "updated_at", "name"}

func (s *Service) CreateTLD(caller Caller, body any) (domain.TLD, error) {
	tld := &domain.TLD{}
	if err := parseTLD(body, tld); err != nil {
		return domain.TLD{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(caller, "create_tld", nil); err != nil {
		return domain.TLD{}, err
	}
	if nameTaken(s.tlds, "", tld.Name, tldName) {
		return domain.TLD{}, errDuplicateTLD
	}
	tld.ID, tld.CreatedAt = s.newID(), s.timestamp()
	s.tlds[tld.ID] = tld
	return *tld, nil
}

var errDuplicateTLD = &Error{Kind: KindDuplicateTLD, Message: "Duplicate Tld"}

func tldName(tld *domain.TLD) (string, string) { return tld.ID, tld.Name }

func (s *Service) ListTLDs(caller Caller, query ListQuery) (Page[domain.TLD], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return list(s, caller, "find_tlds", s.tlds, query, tldColumn)
}

func (s *Service) GetTLD(caller Caller, id string) (domain.TLD, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tld, err := find(s, caller, "get_tld", s.tlds, id, errTLDNotFound)
	if err != nil {
		return domain.TLD{}, err
	}
	return *tld, nil
}

func (s *Service) UpdateTLD(caller Caller, id string, body any) (domain.TLD, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := find(s, caller, "get_tld", s.tlds, id, errTLDNotFound)
	if err != nil {
		return domain.TLD{}, err
	}
	tld := *stored
	if err := parseTLD(body, &tld); err != nil {
		return domain.TLD{}, err
	}
	if err := s.check(caller, "update_tld", nil); err != nil {
		return domain.TLD{}, err
	}
	if nameTaken(s.tlds, tld.ID, tld.Name, tldName) {
		return domain.TLD{}, errDuplicateTLD
	}
	now := s.timestamp()
	tld.UpdatedAt = &now
	*stored = tld
	return tld, nil
}

func (s *Service) DeleteTLD(caller Caller, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tld, err := find(s, caller, "delete_tld", s.tlds, id, errTLDNotFound)
	if err != nil {
		return err
	}
	delete(s.tlds, tld.ID)
	return nil
}

// parseTLD also validates, because Designate does both before it checks the
// policy of a create.
func parseTLD(body any, tld *domain.TLD) error {
	object, err := requireObject(body)
	if err != nil {
		return err
	}
	err = parseMembers(object, map[string]member{
		"id": {current: optionalName(tld.ID)},
		"name": {writable: true, set: func(value any) error {
			name, err := requireText("name", value, 255)
			if err != nil {
				return err
			}
			if strings.HasSuffix(name, ".") || !isDomain(name+".") {
				return valueError("%s is not a TLD", name)
			}
			tld.Name = name
			return nil
		}},
		"description": {writable: true, set: func(value any) (err error) {
			tld.Description, err = readText("description", value, maxDescription)
			return err
		}},
		"created_at": {current: stamp(tld.CreatedAt)},
		"updated_at": {current: stamp(tld.UpdatedAt)},
	}, "tld")
	if err == nil && tld.Name == "" {
		return invalidObject(missing("name", []string{"name"}, "records", 0))
	}
	return err
}

func tldColumn(tld *domain.TLD, name string) any {
	switch name {
	case "id":
		return tld.ID
	case "created_at":
		return tld.CreatedAt
	case "updated_at":
		return optionalTime(tld.UpdatedAt)
	case "name":
		return tld.Name
	case "description":
		return optionalText(tld.Description)
	default:
		return nil
	}
}

// checkZoneName applies the TLDs and the blacklists to a new zone. Without
// TLDs every name is allowed, and administrators may use a blacklisted one.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py#L126-L174
func (s *Service) checkZoneName(caller Caller, name string) error {
	refuse := func(message string) error { return &Error{Kind: KindInvalidZoneName, Message: message} }
	if len(name) > maxZoneName {
		return refuse("Name too long")
	}
	labels := strings.Split(strings.Trim(name, "."), ".")
	if len(labels) < 2 {
		return refuse("More than one label is required")
	}
	if len(s.tlds) > 0 {
		allowed, same := false, false
		for _, tld := range s.tlds {
			for i := range labels {
				allowed = allowed || strings.Join(labels[i:], ".") == tld.Name
			}
			same = same || sameName(tld.Name, strings.TrimRight(name, "."))
		}
		if !allowed {
			return refuse("Invalid TLD")
		}
		if same {
			return refuse("Zone name cannot be the same as a TLD")
		}
	}
	for _, blacklist := range s.blacklists {
		pattern, err := compilePattern(blacklist.Pattern)
		if err == nil && pattern.MatchString(name) && s.check(caller, "use_blacklisted_zone", nil) != nil {
			return refuse("Blacklisted zone name")
		}
	}
	return nil
}
