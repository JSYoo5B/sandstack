package dns

import (
	"encoding/json"
	"math/big"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

const (
	maxInteger     = 1<<31 - 1
	maxDescription = 160
	maxAttribute   = 50
	maxZoneName    = 255
)

// zoneChanges remembers which properties a request body gave a new value.
type zoneChanges map[string]bool

// reachNameServers reports a change that name servers have to learn about.
func (c zoneChanges) reachNameServers() bool {
	for name := range c {
		if name != "description" {
			return true
		}
	}
	return false
}

// parseZone writes a request body into a zone as Designate's API adapter
// does: masters and attributes first, then the other members in order.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/objects/adapters/api_v2/zone.py
func parseZone(body *Object, zone *domain.Zone) (zoneChanges, error) {
	changes := make(zoneChanges)
	if value, ok := body.take("masters"); ok {
		masters, err := readMasters(value)
		if err != nil {
			return nil, unreadable(err)
		}
		zone.Masters = masters
		changes["masters"] = true
	}
	if value, ok := body.take("attributes"); ok {
		attributes, err := readAttributes(value)
		if err != nil {
			return nil, unreadable(err)
		}
		zone.Attributes = attributes
		changes["attributes"] = true
	}
	// A new zone has no properties yet, not even its defaults.
	current := func(value any) any {
		if zone.ID == "" {
			return nil
		}
		return value
	}
	err := parseMembers(body, map[string]member{
		"id":             {current: current(zone.ID)},
		"pool_id":        {writable: true, set: func(value any) error { return setPool(zone, value, changes) }},
		"project_id":     {current: current(zone.ProjectID)},
		"name":           {immutable: true, current: zone.Name, set: func(value any) error { return setZoneName(zone, value) }},
		"email":          {writable: true, set: func(value any) error { return setEmail(zone, value, changes) }},
		"description":    {writable: true, set: func(value any) error { return setZoneDescription(zone, value, changes) }},
		"ttl":            {writable: true, set: func(value any) error { return setZoneTTL(zone, value, changes) }},
		"serial":         {current: current(zone.Serial)},
		"shared":         {current: current(zone.Shared)},
		"status":         {current: current(string(zone.Status))},
		"action":         {current: current(string(zone.Action))},
		"version":        {current: current(int64(zone.Version))},
		"type":           {immutable: true, current: string(zone.Type), set: func(value any) error { return setZoneType(zone, value) }},
		"created_at":     {current: stamp(zone.CreatedAt)},
		"updated_at":     {current: stamp(zone.UpdatedAt)},
		"transferred_at": {},
	}, "zone")
	return changes, err
}

// unstorablePool stands for an integer that Designate's zone takes as a pool ID
// and its UUID column then fails to convert.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/storage/sqlalchemy/types.py#L41-L52
const unstorablePool = "unstorable"

func setPool(zone *domain.Zone, value any, changes zoneChanges) error {
	if zone.ID == "" {
		return checkPool(value)
	}
	pool, err := readID(value)
	if err != nil && value != nil {
		pool, err = unstorablePool, checkPool(value)
	}
	if err != nil {
		return err
	}
	if pool != zone.PoolID {
		zone.PoolID = pool
		changes["pool_id"] = true
	}
	return nil
}

// checkPool only validates, because the scheduler chooses the pool of a new
// zone. Designate reads an integer as a UUID before it reads hexadecimal text.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/objects/fields.py
func checkPool(value any) error {
	if value == nil {
		return nil
	}
	if text, ok := value.(string); ok {
		if _, isInteger := integers.Parse(text); !isInteger {
			_, err := readID(text)
			return err
		}
	}
	if outOfIDRange(value) {
		return &typeError{name: "AttributeError", message: "'int' object has no attribute 'replace'"}
	}
	_, err := pythonInt(value)
	return err
}

func setZoneName(zone *domain.Zone, value any) error {
	name, err := readText("name", value, 255)
	if err != nil {
		return err
	}
	if name == nil {
		return valueError("Field `name' cannot be None")
	}
	if err := checkDomain(*name); err != nil {
		return err
	}
	zone.Name = *name
	return nil
}

func setEmail(zone *domain.Zone, value any, changes zoneChanges) error {
	email, err := readText("email", value, 255)
	if err != nil {
		return err
	}
	if email == nil {
		return &typeError{name: "AttributeError", message: "'NoneType' object has no attribute 'count'"}
	}
	if err := checkEmail(*email); err != nil {
		return err
	}
	if *email != zone.Email {
		zone.Email = *email
		changes["email"] = true
	}
	return nil
}

func setZoneDescription(zone *domain.Zone, value any, changes zoneChanges) error {
	description, err := readText("description", value, maxDescription)
	if err != nil {
		return err
	}
	if !equalValues(zone.Description, optionalText(description)) {
		zone.Description = description
		changes["description"] = true
	}
	return nil
}

func setZoneTTL(zone *domain.Zone, value any, changes zoneChanges) error {
	ttl, err := readInteger("ttl", value, 0, maxInteger)
	if err != nil {
		return err
	}
	if ttl == nil {
		// The column refuses NULL, which Designate does not translate.
		return &Error{Kind: KindUnknown}
	}
	if zone.ID == "" || *ttl != zone.TTL {
		zone.TTL = *ttl
		changes["ttl"] = true
	}
	return nil
}

func setZoneType(zone *domain.Zone, value any) error {
	switch kind := domain.ZoneType(pythonString(value)); kind {
	case domain.ZonePrimary, domain.ZoneSecondary, domain.ZoneCatalog:
		zone.Type = kind
		return nil
	default:
		return valueError("Field value %s is invalid", kind)
	}
}

func readID(value any) (string, error) {
	switch value.(type) {
	case []any, *Object:
		_, err := pythonInt(value)
		return "", err
	}
	if outOfIDRange(value) {
		return "", &typeError{name: "AttributeError", message: "'int' object has no attribute 'replace'"}
	}
	if number, ok := value.(json.Number); ok {
		value = number.String()
	}
	text, ok := value.(string)
	if !ok || !uuids.IsLike(text) {
		return "", valueError("badly formed hexadecimal UUID string")
	}
	return canonicalID(text), nil
}

// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/objects/fields.py
func outOfIDRange(value any) bool {
	var digits string
	switch value := value.(type) {
	case json.Number:
		digits = value.String()
		if typeName(value) == "float" {
			number, _, err := big.ParseFloat(digits, 10, 200, big.ToZero)
			if err != nil {
				return false
			}
			integer, _ := number.Int(nil)
			digits = integer.String()
		}
	case string:
		parsed, ok := integers.Parse(value)
		if !ok {
			return false
		}
		digits = parsed
	default:
		return false
	}
	integer, ok := new(big.Int).SetString(digits, 10)
	return ok && (integer.Sign() < 0 || integer.BitLen() > 128)
}

func readMasters(value any) ([]domain.Master, error) {
	items, ok := value.([]any)
	if !ok {
		return nil, &typeError{name: "TypeError", message: "'" + typeName(value) + "' object is not iterable"}
	}
	masters := make([]domain.Master, 0, len(items))
	for _, item := range items {
		address, ok := item.(string)
		if !ok {
			return nil, &typeError{
				name: "AttributeError", message: "'" + typeName(item) + "' object has no attribute 'split'",
			}
		}
		master := domain.Master{Host: address, Port: domain.DefaultPort}
		if host, port, ok := strings.Cut(address, ":"); ok {
			if digits, valid := integers.Parse(port); valid {
				number, err := readInteger("port", digits, 1, 65535)
				if err != nil {
					return nil, err
				}
				master = domain.Master{Host: host, Port: *number}
			}
		}
		masters = append(masters, master)
	}
	return masters, nil
}

func readAttributes(value any) (map[string]string, error) {
	object, ok := value.(*Object)
	if !ok {
		return nil, &typeError{
			name: "AttributeError", message: "'" + typeName(value) + "' object has no attribute 'items'",
		}
	}
	attributes := make(map[string]string, len(object.names))
	for _, name := range object.names {
		key, err := readText("key", name, maxAttribute)
		if err != nil {
			return nil, err
		}
		text, err := readText("value", object.values[name], maxAttribute)
		if err != nil {
			return nil, err
		}
		if text == nil {
			return nil, valueError("Field `value' cannot be None")
		}
		attributes[*key] = *text
	}
	return attributes, nil
}

// validateZone applies the rules that depend on the zone type.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/objects/zone.py
func validateZone(zone domain.Zone, changes zoneChanges) error {
	refuse := func(validator string, value any, message string) Detail {
		return Detail{Path: []any{"type"}, Validator: validator, ValidatorValue: value, Message: message}
	}
	var details []Detail
	switch zone.Type {
	case domain.ZonePrimary:
		if len(zone.Masters) > 0 {
			details = append(details, refuse("maxItems", []string{"masters"}, "'masters' has more items than allowed"))
		}
		if zone.Email == "" {
			details = append(details, missing("email", "email", "type"))
		}
	case domain.ZoneSecondary:
		if len(zone.Masters) == 0 {
			details = append(details, missing("masters", []string{"masters"}, "type"))
		}
		for _, name := range []string{"email", "ttl"} {
			if changes[name] {
				details = append(details,
					refuse("not_allowed", name, "'"+name+"' can't be specified when type is SECONDARY"))
			}
		}
	}
	if len(details) > 0 {
		return invalidObject(details...)
	}
	if zone.Name == "" {
		return invalidObject(missing("name", []string{"name"}, "records", 0))
	}
	return nil
}

// missing is the refusal of an absent property. The API appends the
// property to the path.
func missing(name string, value any, path ...any) Detail {
	return Detail{
		Path: append(path, name), Validator: "required", ValidatorValue: value,
		Message: "'" + name + "' is a required property",
	}
}
