package integers

import (
	"math/big"
	"strings"
)

// Parse follows Python int's decimal string grammar. A canonical
// decimal string preserves converted values without a machine-integer bound.
// Decimal digits use the same pinned Unicode 16 repertoire as
// NormalizeDecimalDigits.
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/converters.py#L61-L76
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L521-L540
func Parse(value string) (string, bool) {
	text := strings.TrimSpace(value)
	if text == "" {
		return "", false
	}
	var normalized strings.Builder
	if text[0] == '+' || text[0] == '-' {
		normalized.WriteByte(text[0])
		text = text[1:]
	}
	lastDigit := false
	for _, character := range text {
		if digit, ok := decimalDigit(character); ok {
			normalized.WriteByte(digit)
			lastDigit = true
			continue
		}
		if character != '_' || !lastDigit {
			return "", false
		}
		lastDigit = false
	}
	if !lastDigit {
		return "", false
	}
	integer, ok := new(big.Int).SetString(normalized.String(), 10)
	if !ok {
		return "", false
	}
	return integer.String(), true
}
