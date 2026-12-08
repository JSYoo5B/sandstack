package identity

import domain "github.com/JSYoo5B/sandstack/internal/domain/identity"

// Partial DELETE uses the manager's sensitive-aware view only to test existence.
// Public reads and stored values must keep their original, unsubstituted text.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/core.py#L1619-L1729
func domainConfigOptionTruthy(config domain.DomainConfig, group, option string) bool {
	values, _ := config[group].(map[string]any)
	value := values[option]
	text, isString := value.(string)
	if !isString || (group == "ldap" && option == "password") {
		return configTruthy(value)
	}
	sensitive := map[string]any{}
	if ldap, ok := config["ldap"].(map[string]any); ok {
		if password, found := ldap["password"]; found {
			sensitive["password"] = password
		}
	}
	return domainConfigFormattedStringTruthy(text, sensitive)
}

// domainConfigFormattedStringTruthy computes only whether Python's string %
// mapping result is nonempty. Native KeyError, ValueError and TypeError retain
// the original string. No sensitive value is rendered or returned here.
func domainConfigFormattedStringTruthy(format string, sensitive map[string]any) bool {
	unmappedUsed, mappingSeen := false, false
	for index := 0; index < len(format); {
		// A literal or %% necessarily emits something. Errors also retain the
		// nonempty original, so neither case needs the rest of the formatter.
		if format[index] != '%' {
			return true
		}
		index++
		if index == len(format) || format[index] == '%' {
			return true
		}

		var argument any = sensitive
		if format[index] == '(' {
			start, depth := index+1, 1
			index++
			for index < len(format) && depth > 0 {
				switch format[index] {
				case '(':
					depth++
				case ')':
					depth--
				}
				index++
			}
			if depth != 0 {
				return true
			}
			var found bool
			argument, found = sensitive[format[start:index-1]]
			if !found {
				return true
			}
			mappingSeen = true
		} else {
			// A dict supplies one positional argument. Once a mapping key has
			// appeared, later conversions must use mapping keys too.
			if unmappedUsed || mappingSeen {
				return true
			}
			unmappedUsed = true
		}

		for index < len(format) && isDomainConfigFormatFlag(format[index]) {
			index++
		}
		for index < len(format) && format[index] >= '0' && format[index] <= '9' {
			if format[index] != '0' {
				// Positive width pads even an empty string. An overflowing
				// width is an error and retains the nonempty original.
				return true
			}
			index++
		}
		if index < len(format) && format[index] == '*' {
			return true // A dict cannot provide positional width/precision.
		}

		precision := -1
		if index < len(format) && format[index] == '.' {
			index++
			precision = 0
			for index < len(format) && format[index] >= '0' && format[index] <= '9' {
				digit := int(format[index] - '0')
				if precision > (2147483647-digit)/10 {
					return true // CPython rejects precision above signed INT_MAX.
				}
				precision = precision*10 + digit
				index++
			}
		}
		if index < len(format) && (format[index] == 'h' || format[index] == 'l' || format[index] == 'L') {
			index++ // Python ignores a single C length modifier.
		}
		if index == len(format) {
			return true
		}
		switch format[index] {
		case 's':
			if precision != 0 {
				text, ok := argument.(string)
				if !ok || text != "" {
					return true
				}
			}
		case 'r', 'a':
			if precision != 0 {
				return true // Every JSON value has a nonempty representation.
			}
		default:
			// Numeric/character conversions emit at least one character;
			// invalid conversions retain the nonempty original instead.
			return true
		}
		index++
	}
	return false
}

func isDomainConfigFormatFlag(value byte) bool {
	return value == '#' || value == '0' || value == '-' || value == ' ' || value == '+'
}
