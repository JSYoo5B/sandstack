// Package uuids recognizes identifiers the way OpenStack services do.
package uuids

import "strings"

// IsLike follows oslo.utils is_uuid_like: it accepts the 32 hexadecimal
// digits of a UUID with optional hyphens, braces, and urn:uuid: prefix.
func IsLike(value string) bool {
	hex := strings.ReplaceAll(strings.ReplaceAll(value, "urn:", ""), "uuid:", "")
	hex = strings.ReplaceAll(strings.Trim(hex, "{}"), "-", "")
	if len(hex) != 32 {
		return false
	}
	for _, r := range hex {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}
