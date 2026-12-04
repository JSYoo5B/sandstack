package identity

const ImmutableOption = "immutable"

type Attributes map[string]any

func (a Attributes) Clone() Attributes {
	if a == nil {
		return nil
	}
	clone := make(Attributes, len(a))
	for key, value := range a {
		clone[key] = cloneValue(value)
	}
	return clone
}

func (a Attributes) Flag(name string) bool {
	value, _ := a[name].(bool)
	return value
}

func cloneValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return map[string]any(Attributes(typed).Clone())
	case Attributes:
		return typed.Clone()
	case []any:
		clone := make([]any, len(typed))
		for i, item := range typed {
			clone[i] = cloneValue(item)
		}
		return clone
	case []string:
		return append([]string(nil), typed...)
	default:
		return value
	}
}

func cloneString(value *string) *string {
	if value == nil {
		return nil
	}
	clone := *value
	return &clone
}
