package dns

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

// recordSetDraft is a record set with a request body applied to it.
type recordSetDraft struct {
	domain.RecordSet
	// notText holds the records that were not JSON strings. They match no
	// record type.
	notText map[string]bool
}

// parseRecordSet writes a request body into a record set: records first,
// then the other members in order. Records that stay keep their identity and
// repeated ones are stored once.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/objects/adapters/api_v2/recordset.py
func parseRecordSet(body *Object, stored domain.RecordSet) (recordSetDraft, error) {
	draft := recordSetDraft{RecordSet: stored.Clone(), notText: make(map[string]bool)}
	if value, ok := body.take("records"); ok {
		if err := draft.replaceRecords(value); err != nil {
			return draft, err
		}
	}
	set := &draft.RecordSet
	current := func(value any) any {
		if set.ID == "" {
			return nil
		}
		return value
	}
	err := parseMembers(body, map[string]member{
		"id":         {current: current(set.ID)},
		"zone_id":    {current: current(set.ZoneID)},
		"project_id": {current: current(set.ProjectID)},
		"name":       {immutable: true, current: set.Name, set: func(value any) error { return setRecordSetName(set, value) }},
		"zone_name":  {current: current(set.ZoneName)},
		"type":       {immutable: true, current: set.Type, set: func(value any) error { return setRecordSetType(set, value) }},
		"description": {writable: true, set: func(value any) (err error) {
			set.Description, err = readText("description", value, maxDescription)
			return err
		}},
		"ttl": {writable: true, set: func(value any) (err error) {
			set.TTL, err = readInteger("ttl", value, 0, maxInteger)
			return err
		}},
		"status":     {current: current(string(stored.Status()))},
		"action":     {current: current(string(stored.Action()))},
		"version":    {current: current(int64(set.Version))},
		"created_at": {current: stamp(set.CreatedAt)},
		"updated_at": {current: stamp(set.UpdatedAt)},
	}, "recordset")
	return draft, err
}

func (d *recordSetDraft) replaceRecords(value any) error {
	items, ok := value.([]any)
	if !ok {
		return invalidObject(Detail{
			Path: []any{"records"}, Validator: "type", ValidatorValue: []string{"list"},
			Message: "'" + pythonString(value) + "' is not a valid list of records",
		})
	}
	var wanted []string
	for _, item := range items {
		switch item.(type) {
		case []any, *Object:
			return unreadable(&typeError{name: "TypeError", message: "unhashable type: '" + typeName(item) + "'"})
		}
		data := pythonString(item)
		if _, isText := item.(string); !isText {
			d.notText[data] = true
		}
		if !slices.Contains(wanted, data) {
			wanted = append(wanted, data)
		}
	}
	var records []domain.Record
	for _, record := range d.Records {
		if at := slices.Index(wanted, record.Data); at >= 0 {
			records = append(records, record)
			wanted = slices.Delete(wanted, at, at+1)
		}
	}
	for _, data := range wanted {
		records = append(records, domain.Record{Data: data})
	}
	d.Records = records
	return nil
}

func setRecordSetName(set *domain.RecordSet, value any) error {
	name, err := readText("name", value, 255)
	if err != nil || name == nil {
		return err
	}
	if err := checkHost(*name); err != nil {
		return err
	}
	set.Name = *name
	return nil
}

func setRecordSetType(set *domain.RecordSet, value any) error {
	kind, err := readText("type", value, 0)
	if err != nil || kind == nil {
		return err
	}
	set.Type = *kind
	return nil
}

// validate checks the records against the record set's type.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/objects/recordset.py
func (d recordSetDraft) validate() error {
	check, ok := recordTypes[d.Type]
	if !ok {
		kind := d.Type
		if kind == "" {
			kind = "None"
		}
		return invalidObject(Detail{
			Path: []any{"recordset", "type"}, Validator: "value", ValidatorValue: []any{optionalName(d.Type)},
			Message: "'" + kind + "' is not a valid record type",
		})
	}
	var details []Detail
	for i, record := range d.Records {
		err := check(record.Data)
		if failure, ok := err.(*typeError); ok {
			return unreadable(failure)
		}
		if err == nil && d.Type == "SVCB" && strings.Contains(d.Name, "_dns") {
			err = checkDNSServer(record.Data)
		}
		if err != nil || d.notText[record.Data] {
			details = append(details, Detail{
				Path: []any{"records", i}, Validator: "format", ValidatorValue: []string{d.Type},
				Message: "'" + record.Data + "' is not a '" + d.Type + "' Record",
			})
		}
	}
	if err := d.validateName(); err != nil {
		return err
	}
	if len(details) > 0 {
		return invalidObject(details...)
	}
	return nil
}

func (d recordSetDraft) validateName() error {
	var err error
	switch {
	case d.Type == "NS" && d.Name == "":
		return invalidObject(missing("name", []string{"name"}, "records", 0))
	case d.Type == "NS":
		err = checkDomain(d.Name)
	case d.Type == "SRV" && d.Name != "":
		err = checkServiceName(d.Name)
	}
	if err != nil {
		return &Error{Kind: KindInvalidObject, Message: "name is invalid"}
	}
	return nil
}

func optionalName(name string) any {
	if name == "" {
		return nil
	}
	return name
}

var tlsaName = regexp.MustCompile(`^_(\d{1,5})\._[a-zA-Z]+\.`)

// checkTLSAName requires the _port._protocol prefix of RFC 6698.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/api/v2/controllers/zones/recordsets.py
func checkTLSAName(name string) error {
	match := tlsaName.FindStringSubmatch(name)
	if match == nil {
		return badRequest("TLSA recordset name must follow the format _port._protocol.domain " +
			"(e.g. _443._tcp.example.com.) as required by RFC 6698 Section 3")
	}
	if port, _ := pythonInt(match[1]); port > 65535 {
		return badRequest(fmt.Sprintf(
			"TLSA recordset name contains invalid port %d: port must be in range 0-65535", port))
	}
	return nil
}
