package network

import (
	"bytes"
	"encoding/json"
)

type actionBodyShape int

const (
	actionBodyMalformed actionBodyShape = iota
	actionBodyAbsent
	actionBodyUnreadable
	actionBodyObject
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L241-L254
func readActionBody(data []byte, resource string) (map[string]json.RawMessage, actionBodyShape) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || isNull(trimmed) {
		return map[string]json.RawMessage{}, actionBodyAbsent
	}
	if !json.Valid(trimmed) {
		return nil, actionBodyMalformed
	}
	fields, err := readObject(trimmed)
	if err != nil || fields == nil {
		return nil, actionBodyUnreadable
	}
	if raw, found := fields[resource]; found {
		if nested, err := readObject(raw); err != nil || nested == nil {
			return nil, actionBodyUnreadable
		}
	}
	return fields, actionBodyObject
}
