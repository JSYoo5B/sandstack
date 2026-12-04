package policy

import "maps"

type Target map[string]any

func FlattenTarget(nested map[string]any) Target {
	flat := Target{}
	flatten(flat, "", nested)
	return flat
}

func flatten(flat Target, prefix string, nested map[string]any) {
	for key, value := range nested {
		if prefix != "" {
			key = prefix + "." + key
		}
		if mapping, ok := asMapping(value); ok {
			flatten(flat, key, mapping)
			continue
		}
		flat[key] = value
	}
}

type Credentials struct {
	UserID          string
	UserDomainID    string
	ProjectID       string
	ProjectDomainID string
	DomainID        string
	SystemScope     string
	Roles           []string
	Extra           map[string]any
}

func (c Credentials) Values() map[string]any {
	values := map[string]any{
		"user_id":           optional(c.UserID),
		"user_domain_id":    optional(c.UserDomainID),
		"project_id":        optional(c.ProjectID),
		"project_domain_id": optional(c.ProjectDomainID),
		"domain_id":         optional(c.DomainID),
		"system_scope":      optional(c.SystemScope),
		"roles":             append([]string{}, c.Roles...),
	}
	maps.Copy(values, c.Extra)
	return values
}

func optional(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func (c Credentials) Scope() string {
	return TokenScope(c.Values())
}
