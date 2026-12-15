package compute

import (
	"encoding/json"
	"errors"
	"unicode/utf8"
)

const (
	lockedReasonVersion  = 73
	maxLockedReasonChars = 255
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/lock_server.py#L22-L37
func parseLockReason(raw json.RawMessage, version microversion) (string, error) {
	if !version.atLeast(lockedReasonVersion) || string(raw) == "null" {
		return "", nil
	}
	fields, err := readUniqueObject(raw)
	if err != nil {
		return "", errors.New("Invalid input for field 'lock'.")
	}
	var reason string
	for key, value := range fields {
		if key != "locked_reason" {
			return "", additionalPropertyError(key)
		}
		text, ok := jsonString(value)
		if !ok || text == "" || utf8.RuneCountInString(text) > maxLockedReasonChars {
			return "", errors.New("Invalid input for field 'locked_reason'.")
		}
		reason = text
	}
	return reason, nil
}

func lockedReason(reason string) *string {
	if reason == "" {
		return nil
	}
	return &reason
}
