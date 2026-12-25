package baremetal

import (
	"fmt"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

const (
	mainPhase               = "main"
	maximumRulePriority     = 9999
	pluginData              = "plugin_data"
	sensitiveRuleRefusal    = "Inspection rules cannot have the sensitive flag unset."
	missingUUID             = "Field `uuid' cannot be None"
	unorderedArgumentsError = "args must be either a list or dictionary"
)

// ruleOperation is an operator of a condition or an action, with the arguments
// that its plugin requires and accepts.
type ruleOperation struct {
	name               string
	required, optional []string
}

// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/inspection_rules/actions.py
var ruleActions = []ruleOperation{
	{"fail", []string{"msg"}, nil},
	{"log", []string{"msg"}, []string{"level"}},
	{"set-attribute", []string{"path", "value"}, nil},
	{"extend-attribute", []string{"path", "value"}, []string{"unique"}},
	{"del-attribute", []string{"path"}, nil},
	{"set-capability", []string{"name", "value"}, nil},
	{"unset-capability", []string{"name"}, nil},
	{"add-trait", []string{"name"}, nil},
	{"remove-trait", []string{"name"}, nil},
	{"set-plugin-data", []string{"path", "value", pluginData}, nil},
	{"extend-plugin-data", []string{"path", "value", pluginData}, []string{"unique"}},
	{"unset-plugin-data", []string{"path", pluginData}, nil},
	{"set-port-attribute", []string{"port_id", "path", "value"}, nil},
	{"extend-port-attribute", []string{"port_id", "path", "value"}, []string{"unique"}},
	{"del-port-attribute", []string{"port_id", "path"}, nil},
	{"api-call", []string{"url"}, []string{"headers", "proxies", "timeout", "retries", "backoff_factor"}},
}

// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/inspection_rules/operators.py
var ruleOperators = []ruleOperation{
	{"eq", []string{"values"}, []string{"force_strings"}},
	{"lt", []string{"values"}, []string{"force_strings"}},
	{"gt", []string{"values"}, []string{"force_strings"}},
	{"is-empty", []string{"value"}, nil},
	{"in-net", []string{"address", "subnet"}, nil},
	{"matches", []string{"value", "regex"}, nil},
	{"contains", []string{"value", "regex"}, nil},
	{"one-of", []string{"value"}, []string{"values"}},
	{"is-none", []string{"value"}, nil},
	{"is-true", []string{"value"}, nil},
	{"is-false", []string{"value"}, nil},
}

// ruleItems is the schema of the conditions or the actions of a rule.
func ruleItems(operations []ruleOperation, inverted bool, minimum int, multiple []string) property {
	names := make([]string, 0, 2*len(operations))
	for _, operation := range operations {
		names = append(names, operation.name)
	}
	if inverted {
		for _, operation := range operations {
			names = append(names, "!"+operation.name)
		}
	}
	choice := func(choices []string) property {
		return property{check: func(value any) string {
			if given, ok := value.(string); ok && slices.Contains(choices, given) {
				return ""
			}
			return fmt.Sprintf("%s is not one of %s", Repr(value), Repr(choices))
		}}
	}
	container := property{types: []string{"array", "object"}}
	item := objectSchema{
		required: []string{"op", "args"}, open: true,
		properties: map[string]property{"op": choice(names), "args": container, "loop": container},
	}
	if multiple != nil {
		item.properties["multiple"] = choice(multiple)
	}
	return property{types: []string{"array"}, check: func(value any) string {
		items, _ := value.([]any)
		if len(items) < minimum {
			return "[] should be non-empty"
		}
		for _, given := range items {
			if message := item.objectRefusal(given); message != "" {
				return message
			}
			document, _ := given.(map[string]any)
			if message := item.memberRefusal(document, []string{"op", "args", "multiple", "loop"}); message != "" {
				return message
			}
		}
		return ""
	}}
}

// inspectionRuleSchema is the schema of an inspection rule.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/schemas/v1/inspection_rule.py
var inspectionRuleSchema = objectSchema{
	required: []string{"actions"},
	properties: map[string]property{
		"actions":     ruleItems(ruleActions, false, 1, nil),
		"conditions":  ruleItems(ruleOperators, true, 0, []string{"any", "all", "first", "last"}),
		"description": {types: nullableText.types, maxLength: 255},
		"phase":       {types: nullableText.types, maxLength: 16},
		"priority":    {types: []string{"integer"}, minimum: true},
		"sensitive":   strictBoolean, "uuid": nullableText,
	},
}

// checkRule applies the checks that Ironic makes after the schema.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/inspection_rules/validation.py
func checkRule(body map[string]any) error {
	var problems []string
	if phase, given := body["phase"]; given && phase != mainPhase {
		problems = append(problems, "Invalid phase: "+pythonString(phase)+". Valid phases are: "+mainPhase)
	}
	if given, present := body["priority"]; present {
		priority, ok := parseInteger(given)
		if !ok || !priority.IsInt64() || priority.Int64() > maximumRulePriority {
			problems = append(problems, "Priority must be between 0 and 9999 for user-defined rules.")
		}
	}
	for _, group := range []struct {
		field, label string
		operations   []ruleOperation
	}{{"conditions", "condition", ruleOperators}, {"actions", "action", ruleActions}} {
		items, _ := body[group.field].([]any)
		for _, item := range items {
			name := strings.TrimLeft(pythonString(documentOf(item)["op"]), "!")
			index := slices.IndexFunc(group.operations, func(o ruleOperation) bool { return o.name == name })
			if reason := group.operations[index].argumentProblem(documentOf(item)["args"]); reason != "" {
				problems = append(problems,
					fmt.Sprintf("Invalid parameters for %s operator %s: %s", group.label, name, reason))
			}
		}
	}
	switch len(problems) {
	case 0:
		return nil
	case 1:
		return invalid("%s", problems[0])
	default:
		return invalid("Multiple validation errors occurred: %s", strings.Join(problems, "; "))
	}
}

// argumentProblem compares arguments with the signature of the plugin. Ironic
// adds the plugin data itself.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/inspection_rules/base.py
func (o ruleOperation) argumentProblem(args any) string {
	takesData := slices.Contains(o.required, pluginData)
	switch args := args.(type) {
	case []any:
		given := len(args)
		if takesData {
			given++
		}
		if given < len(o.required) {
			return "Not enough arguments provided. Missing: " + strings.Join(o.required[given:], ", ")
		}
		return ""
	case map[string]any:
		var problems, missing, unexpected []string
		for _, name := range o.required {
			if _, given := args[name]; !given && name != pluginData {
				missing = append(missing, name)
			}
		}
		for name := range args {
			if !slices.Contains(o.required, name) && !slices.Contains(o.optional, name) {
				unexpected = append(unexpected, name)
			}
		}
		if len(missing) > 0 {
			problems = append(problems, "missing required argument(s): "+strings.Join(missing, ", "))
		}
		if len(unexpected) > 0 {
			slices.Sort(unexpected)
			problems = append(problems, "unexpected argument(s): "+strings.Join(unexpected, ", "))
		}
		return strings.Join(problems, "; ")
	default:
		return unorderedArgumentsError
	}
}

// InspectionRuleAttributes are the fields of a rule. A sensitive one hides what
// it does.
func InspectionRuleAttributes(rule domain.InspectionRule) map[string]any {
	view := ruleAttributes(rule)
	if rule.Sensitive {
		view["conditions"], view["actions"] = nil, nil
		return view
	}
	view["actions"] = shownRuleItems(rule.Actions, false)
	view["conditions"] = shownRuleItems(rule.Conditions, true)
	return view
}

func ruleAttributes(rule domain.InspectionRule) map[string]any {
	return map[string]any{
		"id": rule.ID, "uuid": rule.UUID, "created_at": timeText(&rule.CreatedAt),
		"updated_at": timeText(rule.UpdatedAt), "description": optional(rule.Description),
		"phase": optional(rule.Phase), "priority": rule.Priority, "sensitive": rule.Sensitive,
		"actions": rule.Actions, "conditions": rule.Conditions,
	}
}

// shownRuleItems drops the members that Ironic stores without showing them.
func shownRuleItems(items []any, condition bool) []any {
	shown := make([]any, len(items))
	for i, item := range items {
		stored := documentOf(item)
		view := map[string]any{"op": stored["op"], "args": stored["args"]}
		if !isEmptyContainer(stored["loop"]) {
			view["loop"] = stored["loop"]
			if condition {
				view["multiple"] = "any"
				if multiple, given := stored["multiple"]; given {
					view["multiple"] = multiple
				}
			}
		}
		shown[i] = view
	}
	return shown
}

func isEmptyContainer(value any) bool {
	switch value := value.(type) {
	case []any:
		return len(value) == 0
	case map[string]any:
		return len(value) == 0
	default:
		return true
	}
}

func storeRule(rule *domain.InspectionRule, body map[string]any) {
	rule.Description, rule.Phase = textOf(body["description"]), textOf(body["phase"])
	rule.Priority = 0
	if priority, ok := parseInteger(body["priority"]); ok {
		rule.Priority = int(priority.Int64())
	}
	rule.Sensitive, _ = body["sensitive"].(bool)
	rule.Actions, _ = domain.CloneValue(body["actions"]).([]any)
	rule.Conditions, _ = domain.CloneValue(body["conditions"]).([]any)
}

func ruleNotFound(uuid string) error {
	return refuse(KindNotFound, "Rule %s could not be found.", uuid)
}

func checkRuleUUID(uuid string) error {
	if !uuids.IsLike(uuid) {
		return invalid("Schema error: %s is not a 'uuid'", pythontext.Repr(uuid))
	}
	return nil
}

// CreateInspectionRule adds a rule. No inspection of the fake driver applies
// it, so an address in it is never contacted.
func (s *Service) CreateInspectionRule(caller Caller, body map[string]any) (domain.InspectionRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if message := inspectionRuleSchema.firstRefusal(body,
		"actions", "conditions", "description", "phase", "priority", "sensitive", "uuid"); message != "" {
		return domain.InspectionRule{}, invalid("Schema error: %s", message)
	}
	if err := s.authorize(caller, "inspection_rule:create", nil); err != nil {
		return domain.InspectionRule{}, err
	}
	if err := checkRule(body); err != nil {
		return domain.InspectionRule{}, err
	}
	rule := &domain.InspectionRule{CreatedAt: s.now()}
	storeRule(rule, body)
	if rule.Phase == nil {
		rule.Phase = textOf(mainPhase)
	}
	rule.UUID, _ = body["uuid"].(string)
	if rule.UUID == "" {
		rule.UUID = s.newUUID()
	}
	if s.inspectionRules[rule.UUID] != nil {
		return domain.InspectionRule{}, conflict("A rule with UUID %s already exists.", rule.UUID)
	}
	rule.ID = s.nextID()
	s.inspectionRules[rule.UUID] = rule
	return rule.Clone(), nil
}

func (s *Service) allowedRule(caller Caller, uuid, action string) (*domain.InspectionRule, error) {
	if err := checkRuleUUID(uuid); err != nil {
		return nil, err
	}
	if err := s.authorize(caller, action, nil); err != nil {
		return nil, err
	}
	rule := s.inspectionRules[uuid]
	if rule == nil {
		return nil, ruleNotFound(uuid)
	}
	return rule, nil
}

// InspectionRule returns one rule.
func (s *Service) InspectionRule(caller Caller, uuid string) (domain.InspectionRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rule, err := s.allowedRule(caller, uuid, "inspection_rule:get")
	if err != nil {
		return domain.InspectionRule{}, err
	}
	return rule.Clone(), nil
}

// InspectionRules lists every rule.
func (s *Service) InspectionRules(caller Caller, page Page) ([]domain.InspectionRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorize(caller, "inspection_rule:get", nil); err != nil {
		return nil, err
	}
	limit, err := page.validate([]string{"actions", "conditions"}, []string{
		"id", "uuid", "priority", "description", "sensitive", "phase", "created_at", "updated_at",
	})
	if err != nil {
		return nil, err
	}
	if page.Marker != "" && s.inspectionRules[page.Marker] == nil {
		return nil, ruleNotFound(page.Marker)
	}
	stored := byID(s.inspectionRules, func(rule *domain.InspectionRule) int { return rule.ID })
	stored = paginate(stored, page, limit,
		func(rule *domain.InspectionRule) string { return rule.UUID },
		func(rule *domain.InspectionRule) any { return ruleAttributes(*rule)[page.SortKey] })
	rules := make([]domain.InspectionRule, len(stored))
	for i, rule := range stored {
		rules[i] = rule.Clone()
	}
	return rules, nil
}

// UpdateInspectionRule applies a JSON Patch. A sensitive rule stays sensitive.
func (s *Service) UpdateInspectionRule(caller Caller, uuid string, body any) (domain.InspectionRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	patch, err := parsePatch(body)
	if err != nil {
		return domain.InspectionRule{}, err
	}
	rule, err := s.allowedRule(caller, uuid, "inspection_rule:update")
	if err != nil {
		return domain.InspectionRule{}, err
	}
	if sensitive := patch.values("/sensitive"); len(sensitive) > 0 && rule.Sensitive && sensitive[0] == false {
		return domain.InspectionRule{}, invalid("Couldn't apply patch '%s'. Reason: %s", patch.repr(),
			sensitiveRuleRefusal)
	}
	attributes := ruleAttributes(rule.Clone())
	attributes["priority"] = numberOf(rule.Priority)
	if rule.Conditions == nil {
		attributes["conditions"] = []any{}
	}
	patched, err := patch.hiding("actions", "conditions").apply(attributes)
	if err != nil {
		return domain.InspectionRule{}, err
	}
	keepKnown(patched, inspectionRuleSchema)
	if err := inspectionRuleSchema.check("patch", patched); err != nil {
		return domain.InspectionRule{}, err
	}
	if err := coerce(patched, nil, []string{"uuid"}); err != nil {
		return domain.InspectionRule{}, err
	}
	if err := checkRule(patched); err != nil {
		return domain.InspectionRule{}, err
	}
	// Ironic looks the row up by the patched UUID.
	switch given := patched["uuid"]; given {
	case rule.UUID:
	case nil:
		return domain.InspectionRule{}, refuse(KindInternal, missingUUID)
	default:
		return domain.InspectionRule{}, ruleNotFound(pythonString(given))
	}
	storeRule(rule, patched)
	now := s.now()
	rule.UpdatedAt = &now
	return rule.Clone(), nil
}

// DeleteInspectionRule removes a rule.
func (s *Service) DeleteInspectionRule(caller Caller, uuid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.allowedRule(caller, uuid, "inspection_rule:delete"); err != nil {
		return err
	}
	delete(s.inspectionRules, uuid)
	return nil
}
