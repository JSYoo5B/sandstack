// Package addresslike describes the SQL LIKE patterns that Neutron applies to
// the addresses of ports.
package addresslike

import "strings"

const addressCharacters = "0123456789abcdefABCDEF:."

// EscapeDependsOnDatabase reports whether databases may answer an address
// substring with a backslash differently. MySQL and PostgreSQL read a backslash
// as an escape and SQLite as itself, so SQLite never matches such a pattern.
// The others do not match it either when it needs a character that no address
// holds, as in 10\.0\.0\.[0-9]+. A backslash at the end escapes the wildcard
// that Neutron appends.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L2646-L2657
func EscapeDependsOnDatabase(operand string) bool {
	escaped, found := false, false
	for _, char := range operand {
		if char == '\\' && !escaped {
			escaped, found = true, true
			continue
		}
		wildcard := !escaped && (char == '%' || char == '_')
		if char > ' ' && char <= '~' && !wildcard && !strings.ContainsRune(addressCharacters, char) {
			return false
		}
		escaped = false
	}
	return found && !escaped
}
