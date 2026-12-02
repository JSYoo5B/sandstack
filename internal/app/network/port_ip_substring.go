package network

import domain "github.com/JSYoo5B/sandstack/internal/domain/network"

func matchesPortAddressSubstrings(port domain.Port, operands []string) bool {
	if len(operands) == 0 {
		return true
	}
	if !port.FixedIP.IsValid() {
		return false
	}
	address := port.FixedIP.String()
	for _, operand := range operands {
		if matchAddressLike(address, "%"+operand+"%") {
			return true
		}
	}
	return false
}

// Canonical IPv4 addresses are ASCII. Percent matches any byte sequence and
// underscore matches one byte; all other bytes, including dots, are literal.
func matchAddressLike(address, pattern string) bool {
	position, token := 0, 0
	star, retry := -1, 0
	for position < len(address) {
		switch {
		case token < len(pattern) && pattern[token] == '%':
			star, retry = token, position
			token++
		case token < len(pattern) && (pattern[token] == '_' || pattern[token] == address[position]):
			position++
			token++
		case star >= 0:
			retry++
			position, token = retry, star+1
		default:
			return false
		}
	}
	for token < len(pattern) && pattern[token] == '%' {
		token++
	}
	return token == len(pattern)
}
