package integers

import (
	"math/big"
	"strings"
	"unicode"
)

// Parse follows Python int's decimal string grammar. A canonical
// decimal string preserves converted values without a machine-integer bound.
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
		if digit, ok := integerFilterDigit(character); ok {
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

func integerFilterDigit(character rune) (byte, bool) {
	if character >= '0' && character <= '9' {
		return byte(character), true
	}
	for _, interval := range unicode.Nd.R16 {
		if uint32(character) >= uint32(interval.Lo) && uint32(character) <= uint32(interval.Hi) &&
			(uint32(character)-uint32(interval.Lo))%uint32(interval.Stride) == 0 {
			return '0' + byte((uint32(character)-uint32(interval.Lo))/uint32(interval.Stride)%10), true
		}
	}
	for _, interval := range unicode.Nd.R32 {
		if uint32(character) >= interval.Lo && uint32(character) <= interval.Hi &&
			(uint32(character)-interval.Lo)%interval.Stride == 0 {
			return '0' + byte((uint32(character)-interval.Lo)/interval.Stride%10), true
		}
	}
	return 0, false
}
