package identity

// Mapping stores validated federation rules without executing them.
type Mapping struct {
	ID            string
	SchemaVersion string
	Rules         []any
}

func (m Mapping) Clone() Mapping {
	if m.Rules != nil {
		m.Rules = cloneValue(m.Rules).([]any)
	}
	return m
}
