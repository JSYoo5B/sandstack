package identity

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func orderedDomainConfig(config any) OrderedDomainConfig {
	if ordered, ok := config.(OrderedDomainConfig); ok {
		return ordered
	}
	return OrderedDomainConfig{Value: config}
}

func submittedKeys(values map[string]any, order []string) []string {
	if len(order) == len(values) {
		return order
	}
	return slices.Sorted(maps.Keys(values))
}

func validateDomainConfig(submitted any) (domain.DomainConfig, error) {
	ordered := orderedDomainConfig(submitted)
	config := ordered.Value
	if !configTruthy(config) {
		return nil, invalidDomainConfig("No options specified")
	}
	values, ok := config.(map[string]any)
	if !ok {
		return nil, nonObjectDomainConfigError(config)
	}
	for _, group := range submittedKeys(values, ordered.Groups) {
		options, ok := values[group].(map[string]any)
		if !ok || len(options) == 0 {
			return nil, invalidDomainConfig(fmt.Sprintf(
				"The value of group %s specified in the config should be a dictionary of options", group))
		}
		for _, option := range submittedKeys(options, ordered.Options[group]) {
			if err := validateDomainConfigSelector(group, option); err != nil {
				return nil, err
			}
		}
	}
	return domain.DomainConfig(values).Clone(), nil
}

func validateDomainConfigSelector(group, option string) error {
	if group == "" {
		if option != "" {
			return ErrUnexpected
		}
		return nil
	}
	values, found := domainConfigDefaults[group].(map[string]any)
	if !found {
		return invalidDomainConfig(fmt.Sprintf("Group %s is not supported for domain specific configurations", group))
	}
	if option != "" {
		if _, exists := values[option]; !exists && !(group == "ldap" && option == "password") {
			return invalidDomainConfig(fmt.Sprintf(
				"Option %s in group %s is not supported for domain specific configurations", option, group))
		}
	}
	return nil
}

func readableDomainConfig(config domain.DomainConfig) map[string]any {
	result := config.Clone()
	if result == nil {
		return map[string]any{}
	}
	if ldap, ok := result["ldap"].(map[string]any); ok {
		delete(ldap, "password")
		if len(ldap) == 0 {
			delete(result, "ldap")
		}
	}
	return result
}

func selectDomainConfig(config map[string]any, domainID, group, option string) (map[string]any, error) {
	if group == "" {
		if len(config) == 0 {
			return nil, missingDomainConfig(domainID, group, option)
		}
		return config, nil
	}
	values, _ := config[group].(map[string]any)
	if option != "" {
		value, found := values[option]
		if !found {
			return nil, missingDomainConfig(domainID, group, option)
		}
		return map[string]any{option: value}, nil
	}
	if len(values) == 0 {
		return nil, missingDomainConfig(domainID, group, "")
	}
	return map[string]any{group: values}, nil
}

func invalidDomainConfig(reason string) error {
	return RefusedError{Message: "Invalid domain specific configuration: " + reason + "."}
}

func missingDomainConfig(domainID, group, option string) error {
	selection := "any options"
	if group != "" {
		selection = "group " + group
	}
	if option != "" {
		selection = "option " + option + " in group " + group
	}
	return MissingError{Message: "Could not find " + selection + " in domain configuration for domain " + domainID + "."}
}

func firstConfigKey(config map[string]any) string {
	for key := range config {
		return key
	}
	return ""
}

func configTruthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case float64:
		return typed != 0
	case int:
		return typed != 0
	case int64:
		return typed != 0
	case json.Number:
		number, _ := typed.Float64()
		return number != 0
	case []any:
		return len(typed) != 0
	case map[string]any:
		return len(typed) != 0
	}
	return true
}

// The native manager indexes a non-object config before Flask translates a
// resulting TypeError to HTTP 400. IndexError remains an unexpected error.
func nonObjectDomainConfigError(config any) error {
	message := ""
	switch value := config.(type) {
	case bool:
		message = "'bool' object is not iterable"
	case string:
		message = "string indices must be integers, not 'str'"
	case int, int64:
		message = "'int' object is not iterable"
	case float64:
		message = "'float' object is not iterable"
	case json.Number:
		kind := "int"
		if strings.ContainsAny(string(value), ".eE") {
			kind = "float"
		}
		message = "'" + kind + "' object is not iterable"
	case []any:
		index := 0
		group := ""
		switch first := value[0].(type) {
		case bool:
			group = "False"
			if first {
				index, group = 1, "True"
			}
		case int:
			index, group = first, fmt.Sprint(first)
		case int64:
			if first > math.MaxInt || first < math.MinInt {
				return ErrUnexpected
			}
			index, group = int(first), fmt.Sprint(first)
		case json.Number:
			if strings.ContainsAny(string(first), ".eE") {
				message = "list indices must be integers or slices, not float"
				break
			}
			number, err := first.Int64()
			if err != nil || number > math.MaxInt || number < math.MinInt {
				return ErrUnexpected
			}
			index, group = int(number), fmt.Sprint(number)
		default:
			kind := "str"
			switch first.(type) {
			case nil:
				kind = "NoneType"
			case []any:
				kind = "list"
			case map[string]any:
				kind = "dict"
			case float64:
				kind = "float"
			}
			message = "list indices must be integers or slices, not " + kind
		}
		if message != "" {
			break
		}
		if index < 0 {
			index += len(value)
		}
		if index < 0 || index >= len(value) {
			return ErrUnexpected
		}
		options, ok := value[index].(map[string]any)
		if !ok || len(options) == 0 {
			return invalidDomainConfig(fmt.Sprintf(
				"The value of group %s specified in the config should be a dictionary of options", group))
		}
		if group == "0" || group == "False" {
			return ErrUnexpected
		}
		return invalidDomainConfig(fmt.Sprintf(
			"Group %s is not supported for domain specific configurations", group))
	default:
		return ErrUnexpected
	}
	return ValidationError{Message: message}
}
