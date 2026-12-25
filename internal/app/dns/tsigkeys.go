package dns

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

// TSIGKeySortKeys are the sort keys of a TSIG key list.
var TSIGKeySortKeys = []string{"created_at", "id", "updated_at", "name"}

var tsigAlgorithms = []string{
	"hmac-md5", "hmac-sha1", "hmac-sha224", "hmac-sha256", "hmac-sha384", "hmac-sha512",
}

// CreateTSIGKey stores a key for a pool or a zone. Nothing signs messages
// with it.
func (s *Service) CreateTSIGKey(caller Caller, body any) (domain.TSIGKey, error) {
	key := &domain.TSIGKey{}
	if err := parseTSIGKey(body, key); err != nil {
		return domain.TSIGKey{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(caller, "create_tsigkey", nil); err != nil {
		return domain.TSIGKey{}, err
	}
	if err := s.checkTSIGResource(*key); err != nil {
		return domain.TSIGKey{}, err
	}
	if nameTaken(s.tsigKeys, "", key.Name, tsigKeyName) {
		return domain.TSIGKey{}, errDuplicateTSIGKey
	}
	key.ID, key.CreatedAt = s.newID(), s.timestamp()
	s.tsigKeys[key.ID] = key
	return *key, nil
}

var errDuplicateTSIGKey = &Error{Kind: KindDuplicateTSIGKey, Message: "Duplicate TsigKey"}

func tsigKeyName(key *domain.TSIGKey) (string, string) { return key.ID, key.Name }

func (s *Service) checkTSIGResource(key domain.TSIGKey) error {
	kind, exists := "pool", key.ResourceID == DefaultPoolID
	if key.Scope == domain.ScopeZone {
		_, exists = s.zones[key.ResourceID]
		kind = "zone"
	}
	if !exists {
		return &Error{
			Kind:    KindInvalidTSIGKey,
			Message: "Resource ID " + key.ResourceID + " is not a valid " + kind,
		}
	}
	return nil
}

func (s *Service) ListTSIGKeys(caller Caller, query ListQuery) (Page[domain.TSIGKey], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return list(s, caller, "find_tsigkeys", s.tsigKeys, query, tsigKeyColumn)
}

func (s *Service) GetTSIGKey(caller Caller, id string) (domain.TSIGKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key, err := find(s, caller, "get_tsigkey", s.tsigKeys, id, errTSIGKeyNotFound)
	if err != nil {
		return domain.TSIGKey{}, err
	}
	return *key, nil
}

func (s *Service) UpdateTSIGKey(caller Caller, id string, body any) (domain.TSIGKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := find(s, caller, "get_tsigkey", s.tsigKeys, id, errTSIGKeyNotFound)
	if err != nil {
		return domain.TSIGKey{}, err
	}
	key := *stored
	if err := parseTSIGKey(body, &key); err != nil {
		return domain.TSIGKey{}, err
	}
	if err := s.check(caller, "update_tsigkey", nil); err != nil {
		return domain.TSIGKey{}, err
	}
	if key.Scope != stored.Scope || key.ResourceID != stored.ResourceID {
		if err := s.checkTSIGResource(key); err != nil {
			return domain.TSIGKey{}, err
		}
	}
	if nameTaken(s.tsigKeys, key.ID, key.Name, tsigKeyName) {
		return domain.TSIGKey{}, errDuplicateTSIGKey
	}
	now := s.timestamp()
	key.UpdatedAt = &now
	*stored = key
	return key, nil
}

func (s *Service) DeleteTSIGKey(caller Caller, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key, err := find(s, caller, "delete_tsigkey", s.tsigKeys, id, errTSIGKeyNotFound)
	if err != nil {
		return err
	}
	delete(s.tsigKeys, key.ID)
	return nil
}

// parseTSIGKey refuses an empty secret before any missing property.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/objects/tsigkey.py
func parseTSIGKey(body any, key *domain.TSIGKey) error {
	object, err := requireObject(body)
	if err != nil {
		return err
	}
	named := key.ID != ""
	err = parseMembers(object, map[string]member{
		"id": {current: optionalName(key.ID)},
		"name": {writable: true, set: func(value any) (err error) {
			key.Name, err = requireText("name", value, 160)
			named = true
			return err
		}},
		"algorithm": {writable: true, set: func(value any) (err error) {
			key.Algorithm, err = readChoice("algorithm", value, tsigAlgorithms...)
			return err
		}},
		"secret": {writable: true, set: func(value any) (err error) {
			key.Secret, err = requireText("secret", value, 160)
			return err
		}},
		"scope": {writable: true, set: func(value any) error {
			scope, err := readChoice("scope", value, string(domain.ScopePool), string(domain.ScopeZone))
			key.Scope = domain.TSIGScope(scope)
			return err
		}},
		"resource_id": {writable: true, set: func(value any) (err error) {
			if value == nil {
				return valueError("Field `resource_id' cannot be None")
			}
			key.ResourceID, err = readID(value)
			return err
		}},
		"created_at": {current: stamp(key.CreatedAt)},
		"updated_at": {current: stamp(key.UpdatedAt)},
	}, "tsigkey")
	if err != nil {
		return err
	}
	if key.Secret == "" {
		return invalidObject(Detail{
			Path: []any{"type"}, Validator: "value", ValidatorValue: []string{"secret"},
			Message: "'secret' should not be empty",
		})
	}
	for _, property := range []struct {
		name string
		set  bool
	}{
		{"name", named}, {"algorithm", key.Algorithm != ""}, {"scope", key.Scope != ""},
		{"resource_id", key.ResourceID != ""},
	} {
		if !property.set {
			return invalidObject(missing(property.name, []string{property.name}, "records", 0))
		}
	}
	return nil
}

func readChoice(field string, value any, choices ...string) (string, error) {
	text, err := requireText(field, value, 0)
	if err == nil && !slices.Contains(choices, text) {
		return "", valueError("Field value %s is invalid", text)
	}
	return text, err
}

func tsigKeyColumn(key *domain.TSIGKey, name string) any {
	switch name {
	case "id":
		return key.ID
	case "created_at":
		return key.CreatedAt
	case "updated_at":
		return optionalTime(key.UpdatedAt)
	case "name":
		return key.Name
	case "algorithm":
		return key.Algorithm
	case "scope":
		return string(key.Scope)
	default:
		return nil
	}
}
