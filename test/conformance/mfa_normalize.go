package conformance

import "sort"

// Authentication response method names and rule alternatives are sets. Request
// method order remains meaningful because proof errors are evaluated in order.
func normalizeAuthenticationResponse(value any) any {
	body, ok := value.(map[string]any)
	if !ok {
		return value
	}
	for _, key := range []string{"token", "receipt"} {
		if resource, ok := body[key].(map[string]any); ok {
			sortAuthenticationList(resource["methods"])
		}
	}
	if failure, ok := body["error"].(map[string]any); ok {
		if identity, ok := failure["identity"].(map[string]any); ok {
			sortAuthenticationList(identity["methods"])
		}
	}
	if rules, ok := body["required_auth_methods"].([]any); ok {
		for _, rule := range rules {
			sortAuthenticationList(rule)
		}
		sortAuthenticationList(rules)
	}
	return body
}

func sortAuthenticationList(value any) {
	if values, ok := value.([]any); ok {
		sort.SliceStable(values, func(i, j int) bool { return sortKey(values[i]) < sortKey(values[j]) })
	}
}
