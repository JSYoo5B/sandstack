package identity

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const defaultMappingSchemaVersion = "1.0"

const projectsJSONIndexPattern = `\{?(\d+)\}?`

var projectsJSONIndex = regexp.MustCompile(`^` + projectsJSONIndexPattern)

type MappedProperties struct {
	User       map[string]any
	GroupIDs   []any
	GroupNames []any
	Projects   []any
}

type ruleProcessor struct {
	honorDomain  bool
	projectsJSON bool
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/federation/utils.py#L469-L1137
func ProcessMappingRules(mapping domain.Mapping, assertionData map[string]any) (MappedProperties, error) {
	version := mapping.SchemaVersion
	if version == "" {
		version = defaultMappingSchemaVersion
	}
	var processor ruleProcessor
	switch version {
	case "1.0":
	case "2.0":
		processor = ruleProcessor{honorDomain: true}
	case "3.0":
		processor = ruleProcessor{honorDomain: true, projectsJSON: true}
	default:
		return MappedProperties{}, ErrUnexpected
	}
	assertion := map[string][]string{}
	for name, value := range assertionData {
		if text, ok := value.(string); ok {
			assertion[name] = strings.Split(text, ";")
		}
	}
	var identityValues []map[string]any
	for _, rawRule := range mapping.Rules {
		rule, ok := rawRule.(map[string]any)
		if !ok {
			return MappedProperties{}, ErrUnexpected
		}
		requirements, _ := rule["remote"].([]any)
		directMaps, applies, err := verifyRequirements(requirements, assertion)
		if err != nil {
			return MappedProperties{}, err
		}
		if !applies {
			continue
		}
		locals, _ := rule["local"].([]any)
		for _, local := range locals {
			updated, err := processor.updateLocal(local, directMaps)
			if err != nil {
				return MappedProperties{}, err
			}
			identityValues = append(identityValues, updated)
		}
	}
	return processor.transform(identityValues)
}

func verifyRequirements(requirements []any, assertion map[string][]string) ([]any, bool, error) {
	directMaps := []any{}
	for _, rawRequirement := range requirements {
		requirement, ok := rawRequirement.(map[string]any)
		if !ok {
			return nil, false, ErrUnexpected
		}
		requirementType, ok := requirement["type"].(string)
		if !ok {
			return nil, false, ErrUnexpected
		}
		values := assertion[requirementType]
		if len(values) == 0 {
			return nil, false, nil
		}
		regex := pyTruthy(requirement["regex"])
		if allowed, ok := requirement["any_one_of"]; ok && allowed != nil {
			matches, err := matchRequirement(allowed, values, regex)
			if err != nil || len(matches) == 0 {
				return nil, false, err
			}
			continue
		}
		if denied, ok := requirement["not_any_of"]; ok && denied != nil {
			matches, err := matchRequirement(denied, values, regex)
			if err != nil || len(matches) > 0 {
				return nil, false, err
			}
			continue
		}
		var mapped any = values
		if blacklist, ok := requirement["blacklist"]; ok && blacklist != nil {
			matches, err := matchRequirement(blacklist, values, regex)
			if err != nil {
				return nil, false, err
			}
			mapped = uniqueStrings(slices.DeleteFunc(slices.Clone(values), func(value string) bool {
				return slices.Contains(matches, value)
			}))
		} else if whitelist, ok := requirement["whitelist"]; ok && whitelist != nil {
			matches, err := matchRequirement(whitelist, values, regex)
			if err != nil {
				return nil, false, err
			}
			mapped = matches
		}
		directMaps = append(directMaps, mapped)
	}
	return directMaps, true, nil
}

func matchRequirement(rawAllowed any, values []string, regex bool) ([]string, error) {
	var allowed []any
	switch typed := rawAllowed.(type) {
	case []any:
		allowed = typed
	case string:
		for _, character := range typed {
			allowed = append(allowed, string(character))
		}
	case map[string]any:
		for key := range typed {
			allowed = append(allowed, key)
		}
		slices.SortFunc(allowed, func(a, b any) int { return strings.Compare(a.(string), b.(string)) })
	default:
		return nil, ErrUnexpected
	}
	if regex {
		var matches []string
		for _, value := range values {
			for _, rawPattern := range allowed {
				pattern, ok := rawPattern.(string)
				if !ok {
					return nil, ErrUnexpected
				}
				expression, err := regexp.Compile(pattern)
				if err != nil {
					return nil, ErrUnexpected
				}
				if expression.MatchString(value) {
					matches = append(matches, value)
					break
				}
			}
		}
		return matches, nil
	}
	for _, item := range allowed {
		switch item.(type) {
		case map[string]any, []any:
			return nil, ErrUnexpected
		}
	}
	var matches []string
	for _, value := range uniqueStrings(values) {
		if slices.Contains(allowed, any(value)) {
			matches = append(matches, value)
		}
	}
	return matches, nil
}

func uniqueStrings(values []string) []string {
	unique := []string{}
	for _, value := range values {
		if !slices.Contains(unique, value) {
			unique = append(unique, value)
		}
	}
	return unique
}

func pyTruthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case []any:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	}
	return true
}

func directMapArgs(directMaps []any) []any {
	args := make([]any, len(directMaps))
	for i, value := range directMaps {
		args[i] = value
		if list, ok := value.([]string); ok && len(list) == 1 {
			args[i] = list[0]
		}
	}
	return args
}

func (p ruleProcessor) updateLocal(rawLocal any, directMaps []any) (map[string]any, error) {
	local, ok := rawLocal.(map[string]any)
	if !ok {
		return nil, ErrUnexpected
	}
	updated := make(map[string]any, len(local))
	for key, rule := range local {
		value, err := p.processRuleMapping(directMaps, key, rule)
		if err != nil {
			return nil, err
		}
		updated[key] = value
	}
	return updated, nil
}

func (p ruleProcessor) processRuleMapping(directMaps []any, key string, rule any) (any, error) {
	if text, isText := rule.(string); p.projectsJSON && (key == "projects_json" || key == "projects" && isText) {
		if !isText {
			return nil, ErrUnexpected
		}
		return projectsJSONValue(directMaps, key, text)
	}
	switch typed := rule.(type) {
	case map[string]any:
		return p.updateLocal(typed, directMaps)
	case []any:
		items := make([]any, len(typed))
		for i, item := range typed {
			updated, err := p.updateLocal(item, directMaps)
			if err != nil {
				return nil, err
			}
			items[i] = updated
		}
		return items, nil
	case string:
		value, err := pyFormat(typed, directMapArgs(directMaps))
		if err != nil {
			return nil, ErrUnexpected
		}
		return value, nil
	}
	return nil, ErrUnexpected
}

func projectsJSONValue(directMaps []any, key, rule string) (any, error) {
	match := projectsJSONIndex.FindStringSubmatch(rule)
	if match == nil {
		return nil, ValidationError{Message: fmt.Sprintf(
			"The rule [%s] for key [%s] does not match the expected pattern [%s].",
			rule, key, projectsJSONIndexPattern)}
	}
	index, err := strconv.Atoi(match[1])
	if err != nil || index >= len(directMaps) {
		return nil, ErrUnexpected
	}
	value := directMapArgs(directMaps)[index]
	if text, ok := value.(string); ok {
		decoded, err := decodePythonJSON(text)
		if err != nil {
			return nil, ErrUnexpected
		}
		value = decoded
	} else {
		list := value.([]string)
		items := make([]any, len(list))
		for i, item := range list {
			items[i] = item
		}
		value = items
	}
	if messages := validateProjectsJSON(value); len(messages) > 0 {
		slices.Sort(messages)
		return nil, ValidationError{Message: strings.Join(messages, "\n") + "\n"}
	}
	return plainPythonValue(value), nil
}

func validateProjectsJSON(value any) []string {
	var messages []string
	typeError := func(instance any, kind string) bool {
		var matches bool
		switch kind {
		case "array":
			_, matches = instance.([]any)
		case "object":
			_, matches = instance.(pyDict)
		case "string":
			_, matches = instance.(string)
		}
		if !matches {
			messages = append(messages, pyRepr(instance)+" is not of type '"+kind+"'")
		}
		return matches
	}
	var object func(instance any, properties map[string]func(any), required ...string)
	object = func(instance any, properties map[string]func(any), required ...string) {
		if !typeError(instance, "object") {
			return
		}
		dict := instance.(pyDict)
		for _, name := range required {
			if _, found := dict.get(name); !found {
				messages = append(messages, pyRepr(name)+" is a required property")
			}
		}
		var extras []string
		for _, pair := range dict {
			if validate, known := properties[pair.key]; known {
				validate(pair.value)
			} else {
				extras = append(extras, pair.key)
			}
		}
		if len(extras) > 0 {
			slices.Sort(extras)
			quoted := make([]string, len(extras))
			for i, extra := range extras {
				quoted[i] = pyRepr(extra)
			}
			verb := "were"
			if len(extras) == 1 {
				verb = "was"
			}
			messages = append(messages, fmt.Sprintf(
				"Additional properties are not allowed (%s %s unexpected)", strings.Join(quoted, ", "), verb))
		}
	}
	array := func(instance any, item func(any)) {
		if typeError(instance, "array") {
			for _, element := range instance.([]any) {
				item(element)
			}
		}
	}
	text := func(instance any) { typeError(instance, "string") }
	role := func(instance any) { object(instance, map[string]func(any){"name": text}, "name") }
	domainSchema := func(instance any) { object(instance, map[string]func(any){"id": text, "name": text}) }
	project := func(instance any) {
		object(instance, map[string]func(any){
			"name": text, "roles": func(roles any) { array(roles, role) }, "domain": domainSchema,
		}, "name", "roles")
	}
	array(value, project)
	return messages
}

func (p ruleProcessor) transform(identityValues []map[string]any) (MappedProperties, error) {
	if len(identityValues) == 0 {
		return MappedProperties{}, ValidationError{Message: "Could not map any federated user properties to " +
			"identity values. Check debug logs or the mapping used for additional details."}
	}
	var user map[string]any
	groupIDs := []any{}
	groupNames := []any{}
	projects := []any{}
	var domains []any
	groupsByDomain := map[any][]map[string]any{}
	for _, value := range identityValues {
		if rawUser, ok := value["user"]; ok && len(user) == 0 {
			typed, isMap := rawUser.(map[string]any)
			if !isMap {
				return MappedProperties{}, ErrUnexpected
			}
			user = typed
		}
		if rawGroup, ok := value["group"]; ok {
			group, isMap := rawGroup.(map[string]any)
			if !isMap {
				return MappedProperties{}, ErrUnexpected
			}
			if id, found := group["id"]; found {
				if !pyHashable(id) {
					return MappedProperties{}, ErrUnexpected
				}
				groupIDs = appendUnique(groupIDs, id)
			} else if _, found := group["name"]; found {
				groups, err := groupsByName(group, groupsByDomain, &domains)
				if err != nil {
					return MappedProperties{}, err
				}
				groupNames = append(groupNames, groups...)
			}
		}
		if _, ok := value["groups"]; ok {
			groups, err := normalizeGroups(value)
			if err != nil {
				return MappedProperties{}, err
			}
			groupNames = append(groupNames, groups...)
		}
		if rawIDs, ok := value["group_ids"]; ok {
			text, isText := rawIDs.(string)
			if !isText {
				return MappedProperties{}, ErrUnexpected
			}
			for _, id := range pyLiteralEvalList(text) {
				switch id.(type) {
				case []any, pyDict:
					return MappedProperties{}, ErrUnexpected
				}
				groupIDs = appendUnique(groupIDs, id)
			}
		}
		_, hasProjects := value["projects"]
		_, hasProjectsJSON := value["projects_json"]
		if hasProjects || hasProjectsJSON {
			extracted, err := p.extractProjects(value)
			if err != nil {
				return MappedProperties{}, err
			}
			projects = extracted
		}
	}
	if user == nil {
		user = map[string]any{}
	}
	if user["type"] == nil {
		user["type"] = "ephemeral"
	}
	if user["type"] != "ephemeral" && user["type"] != "local" {
		return MappedProperties{}, ValidationError{Message: fmt.Sprintf("User type %s not supported", pyStr(user["type"]))}
	}
	if p.honorDomain && !pyTruthy(user["domain"]) {
		user["domain"] = identityValues[len(identityValues)-1]["domain"]
	}
	return MappedProperties{User: user, GroupIDs: groupIDs, GroupNames: groupNames, Projects: projects}, nil
}

func pyHashable(value any) bool {
	switch value.(type) {
	case map[string]any, []any, pyDict:
		return false
	}
	return true
}

func appendUnique(values []any, value any) []any {
	if slices.Contains(values, value) {
		return values
	}
	return append(values, value)
}

func groupsByName(group map[string]any, byDomain map[any][]map[string]any, domains *[]any) ([]any, error) {
	groupDomain, ok := group["domain"].(map[string]any)
	if !ok {
		return nil, ErrUnexpected
	}
	key := groupDomain["name"]
	if !pyTruthy(key) {
		key = groupDomain["id"]
	}
	if !pyHashable(key) || !pyHashable(group["name"]) {
		return nil, ErrUnexpected
	}
	if !slices.Contains(*domains, key) {
		*domains = append(*domains, key)
	}
	byDomain[key] = append(byDomain[key], group)
	var groups []any
	for _, domainKey := range *domains {
		var names []any
		latest := map[any]map[string]any{}
		for _, candidate := range byDomain[domainKey] {
			name := candidate["name"]
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
			latest[name] = candidate
		}
		for _, name := range names {
			groups = append(groups, latest[name])
		}
	}
	return groups, nil
}

func pyLiteralEvalList(text string) []any {
	if list, ok := pyLiteralList(text); ok {
		return list
	}
	return []any{text}
}

func normalizeGroups(value map[string]any) ([]any, error) {
	groups, ok := value["groups"].(string)
	if !ok {
		return nil, ErrUnexpected
	}
	invalid := ValidationError{Message: fmt.Sprintf("Invalid rule: %s. Both 'groups' and 'domain' keywords "+
		"must be specified.", pyRepr(value))}
	names := pyLiteralEvalList(groups)
	if !strings.Contains(groups, "name") {
		groupDomain, found := value["domain"]
		if !found {
			return nil, invalid
		}
		result := make([]any, len(names))
		for i, name := range names {
			result[i] = map[string]any{"name": name, "domain": groupDomain}
		}
		return result, nil
	}
	result := make([]any, len(names))
	for i, rawName := range names {
		name, isText := rawName.(string)
		if !isText {
			return nil, ErrUnexpected
		}
		result[i] = name
		if strings.HasPrefix(name, "JSON:") {
			decoded, err := decodePythonJSON(strings.TrimLeft(name, "JSON:"))
			if err != nil {
				return nil, ErrUnexpected
			}
			result[i] = decoded
		}
	}
	for i, group := range result {
		hasDomain, err := pyContains(group, "domain")
		if err != nil {
			return nil, err
		}
		if !hasDomain {
			return nil, invalid
		}
		result[i] = plainPythonValue(group)
	}
	return result, nil
}

func (p ruleProcessor) extractProjects(value map[string]any) ([]any, error) {
	var projects []any
	if raw, ok := value["projects"]; ok {
		list, isList := raw.([]any)
		if !isList {
			return nil, ErrUnexpected
		}
		projects = list
	}
	if !p.honorDomain {
		if projects == nil {
			projects = []any{}
		}
		return projects, nil
	}
	if p.projectsJSON {
		if raw, ok := value["projects_json"]; ok {
			list, isList := raw.([]any)
			if !isList {
				return nil, ErrUnexpected
			}
			projects = append(projects, list...)
		}
	}
	for _, raw := range projects {
		project, ok := raw.(map[string]any)
		if !ok {
			return nil, ErrUnexpected
		}
		if !pyTruthy(project["domain"]) {
			project["domain"] = value["domain"]
		}
	}
	if projects == nil {
		projects = []any{}
	}
	return projects, nil
}
