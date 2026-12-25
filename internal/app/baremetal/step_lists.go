package baremetal

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
)

// stepList is the "steps" member of a deploy template or a runbook.
func stepList(step *jsonRule) property {
	return property{types: []string{"array"}, check: func(value any) string {
		steps, _ := value.([]any)
		if len(steps) == 0 {
			return "[] should be non-empty"
		}
		return listOf(step).refusal(value)
	}}
}

// checkDuplicateSteps refuses a step that appears twice. Ironic words the
// refusal for a deploy template in both resources.
func checkDuplicateSteps(steps []any) error {
	counts := map[string]int{}
	for _, item := range steps {
		step := documentOf(item)
		counts["interface: "+pythonString(step["interface"])+", step: "+pythonString(step["step"])]++
	}
	maps.DeleteFunc(counts, func(_ string, count int) bool { return count < 2 })
	if len(counts) == 0 {
		return nil
	}
	return invalid("Deploy template invalid: Duplicate deploy steps. A template cannot have multiple deploy steps "+
		"with the same interface and step. Duplicates: %s.", strings.Join(slices.Sorted(maps.Keys(counts)), "; "))
}

// pruneSteps drops the members of patched steps that the schema does not know,
// as Ironic does before it validates each step.
func pruneSteps(value any, schema *jsonRule) error {
	steps, _ := value.([]any)
	for _, item := range steps {
		maps.DeleteFunc(documentOf(item), func(field string, _ any) bool { return schema.members[field] == nil })
		if message := schema.refusal(item); message != "" {
			return invalid("Schema error for patch: %s", message)
		}
	}
	return nil
}

func keepKnown(body map[string]any, schema objectSchema) {
	maps.DeleteFunc(body, func(field string, _ any) bool {
		_, known := schema.properties[field]
		return !known
	})
}

// storedSteps are the rows of checked steps. The number is the priority of a
// deploy step or the order of a runbook step.
func storedSteps(value any, number string) ([]map[string]any, error) {
	items, _ := value.([]any)
	steps := make([]map[string]any, len(items))
	for i, item := range items {
		step := documentOf(item)
		parsed, ok := parseInteger(step[number])
		if !ok {
			return nil, invalid("Expected an integer for %s: %s", number, pythonString(step[number]))
		}
		steps[i] = map[string]any{
			"interface": step["interface"], "step": step["step"], number: json.Number(parsed.String()),
			"args": domain.CloneDocument(document(documentOf(step["args"]))),
		}
	}
	return steps, nil
}

// mergeSteps keeps the rows that did not change in their place and adds the
// others after them in the order of Ironic's comparison.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/db/sqlalchemy/api.py
func mergeSteps(current, requested []map[string]any) []map[string]any {
	contains := func(steps []map[string]any, wanted map[string]any) bool {
		return slices.ContainsFunc(steps, func(step map[string]any) bool { return Repr(step) == Repr(wanted) })
	}
	merged := slices.DeleteFunc(slices.Clone(current), func(step map[string]any) bool {
		return !contains(requested, step)
	})
	added := slices.DeleteFunc(slices.Clone(requested), func(step map[string]any) bool {
		return contains(current, step)
	})
	slices.SortFunc(added, func(a, b map[string]any) int {
		return cmp.Or(strings.Compare(pythonString(a["interface"]), pythonString(b["interface"])),
			strings.Compare(pythonString(a["step"]), pythonString(b["step"])))
	})
	return append(merged, added...)
}

// maskedSteps are steps with the secrets in their arguments hidden.
func maskedSteps(steps []map[string]any) []any {
	masked := make([]any, len(steps))
	for i, step := range steps {
		view := domain.CloneDocument(step)
		view["args"] = maskDocument(documentOf(step["args"]))
		masked[i] = view
	}
	return masked
}

// checkStepBody validates the body of a deploy template or a runbook.
func checkStepBody(schema objectSchema, name string, body map[string]any) error {
	if err := schema.check(name, body); err != nil {
		return err
	}
	steps, _ := body["steps"].([]any)
	if err := checkDuplicateSteps(steps); err != nil {
		return err
	}
	return coerce(body, nil, []string{"uuid"})
}
