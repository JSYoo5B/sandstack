package compute

import (
	"encoding/json"
	"slices"
	"strings"
)

var schedulerHintFields = []string{"os:scheduler_hints", "OS-SCH-HNT:scheduler_hints"}

var schedulerHintsSchema = schema{
	typeRule("object"),
	propertiesRule(
		property{"group", schema{oneOfTypesRule(
			schema{typeRule("array"), itemsRule(schema{typeRule("string"), uuidFormatRule()})},
			schema{typeRule("string"), uuidFormatRule()},
		)}},
		property{"different_host", schema{oneOfTypesRule(
			schema{typeRule("string"), uuidFormatRule()},
			schema{typeRule("array"), itemsRule(schema{typeRule("string"), uuidFormatRule()})},
		)}},
		property{"same_host", schema{
			typeRule("string", "array"), itemsRule(schema{typeRule("string"), uuidFormatRule()}),
		}},
		property{"query", schema{typeRule("string", "object")}},
		property{"target_cell", schema{typeRule("string"), minLengthRule(1), maxLengthRule(255), nameFormatRule()}},
		property{"different_cell", schema{typeRule("string", "array"), itemsRule(schema{typeRule("string")})}},
		property{"build_near_host_ip", schema{typeRule("string"), ipAddressRule()}},
		property{"cidr", schema{
			typeRule("string"), patternRule(anchoredPattern("^/[0-9a-f.:]+$", `^/[0-9a-f.:]+$`)),
		}},
	),
}

func oneOfTypesRule(branches ...schema) schemaRule {
	return func(value pyValue, path []string) *schemaError {
		var typed *schemaError
		for _, branch := range branches {
			if branch[0](value, path) != nil {
				continue
			}
			if typed = branch[1:].check(value, path); typed == nil {
				return nil
			}
		}
		if typed != nil {
			return typed
		}
		return invalid(value, path, "%s is not valid under any of the given schemas", value.repr())
	}
}

type requestedHints struct {
	values     map[string][]string
	group      string
	unstorable bool
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L87-L151
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L746-L751
func parseSchedulerHints(envelope map[string]json.RawMessage) (requestedHints, error) {
	var selected pyValue
	found := false
	for _, field := range schedulerHintFields {
		raw, ok := envelope[field]
		if !ok {
			continue
		}
		value, err := decodePython(raw)
		if err != nil {
			return requestedHints{}, badCreateRequest("Invalid input for field '" + field + "'.")
		}
		if err := schedulerHintsSchema.check(value, []string{field}); err != nil {
			return requestedHints{}, badCreateRequest(err.Error())
		}
		if !found {
			selected, found = value, true
		}
	}
	return storedSchedulerHints(selected)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2292-L2295
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1666-L1676
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/request_spec.py#L325-L331
func storedSchedulerHints(requested pyValue) (requestedHints, error) {
	hints := requestedHints{values: map[string][]string{}}
	for _, name := range requested.keys {
		if strings.HasPrefix(name, "_nova") {
			continue
		}
		value := requested.fields[name]
		items := []pyValue{value}
		if value.kind == pyList {
			items = value.items
		}
		if name == "group" {
			if value.kind == pyList && len(items) > 0 {
				return requestedHints{}, badCreateRequest("The scheduler hint 'group' must be a single server group ID.")
			}
			if value.kind == pyString {
				hints.group = value.text
			}
		}
		hints.unstorable = hints.unstorable || slices.ContainsFunc(items, func(item pyValue) bool {
			return item.kind == pyNull || item.kind == pyDict || item.kind == pyList
		})
		texts := make([]string, len(items))
		for i, item := range items {
			texts[i] = item.str()
		}
		hints.values[name] = texts
	}
	return hints, nil
}
