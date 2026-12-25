package placement

import (
	"math"
	"slices"
	"strconv"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/placement"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

type parameter struct{ name, value string }

// queryValues keeps the parameters in the order of the request, which decides
// the order of the request groups.
type queryValues []parameter

func parseQuery(raw string) queryValues {
	var values queryValues
	for _, given := range webob.QueryParameters(raw) {
		values = append(values, parameter{name: given.Name, value: given.Value})
	}
	return values
}

func (q queryValues) all(name string) []string {
	var values []string
	for _, entry := range q {
		if entry.name == name {
			values = append(values, entry.value)
		}
	}
	return values
}

// last is the value that WebOb returns for a name. ok is false without one.
func (q queryValues) last(name string) (value string, ok bool) {
	values := q.all(name)
	if len(values) == 0 {
		return "", false
	}
	return values[len(values)-1], true
}

// check validates the last value of each parameter.
func (q queryValues) check(against schema) error {
	document := newObject()
	for _, entry := range q {
		for _, text := range []string{entry.name, entry.value} {
			if message := pythontext.UTF8Error(text); message != "" {
				return badRequest("Invalid query string parameters: %s", message)
			}
		}
		document.set(entry.name, entry.value)
	}
	if message := against.check(document); message != "" {
		return badRequest("Invalid query string parameters: %s", message)
	}
	return nil
}

// parseResources reads the amounts of a resources parameter.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/util.py#L233-L297
func parseResources(value string) ([]app.ResourceAmount, error) {
	const malformed = "Badly formed resources parameter. Expected resources query string parameter in form: " +
		"?resources=VCPU:2,MEMORY_MB:1024. Got: %s."
	if pythontext.TrimSpace(value) == "" {
		return nil, badRequest(malformed, "empty string")
	}
	var resources []app.ResourceAmount
	positions := map[string]int{}
	for _, item := range strings.Split(value, ",") {
		class, given, ok := strings.Cut(item, ":")
		if !ok || strings.Contains(given, ":") {
			return nil, badRequest(malformed, item)
		}
		canonical, ok := integers.Parse(given)
		if !ok {
			return nil, badRequest("Requested resource %s expected positive integer amount. Got: %s.", class, given)
		}
		if strings.HasPrefix(canonical, "-") || canonical == "0" {
			return nil, badRequest("Requested resource %s requires amount >= 1. Got: %s.", class, canonical)
		}
		amount, err := strconv.Atoi(canonical)
		if err != nil {
			amount = math.MaxInt
		}
		index, repeated := positions[class]
		if !repeated {
			positions[class] = len(resources)
			resources = append(resources, app.ResourceAmount{Class: class, Amount: amount})
		} else {
			resources[index].Amount = amount
		}
	}
	return resources, nil
}

// parseTraits reads one value of a required parameter.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/util.py#L338-L425
func parseTraits(value string, allowForbidden, allowAny bool) (required [][]string, forbidden []string, err error) {
	const prefix = "Invalid query string parameters: "
	if alternatives, ok := strings.CutPrefix(value, "in:"); ok {
		if !allowAny {
			return nil, nil, badRequest(prefix+"The format 'in:HW_CPU_X86_VMX,CUSTOM_MAGIC' only supported "+
				"since microversion 1.39. Got: %s", value)
		}
		traits := splitTrimmed(alternatives)
		if slices.Contains(traits, "") {
			return nil, nil, badRequest(prefix+"Expected 'required' parameter value of the form: "+
				"in:HW_CPU_X86_VMX,CUSTOM_MAGIC. Got an empty trait in: %s", value)
		}
		if slices.ContainsFunc(traits, isForbidden) {
			return nil, nil, badRequest(prefix+"The format 'in:HW_CPU_X86_VMX,CUSTOM_MAGIC' does not "+
				"support forbidden traits. Got: %s", value)
		}
		return [][]string{traits}, nil, nil
	}
	empty := false
	for _, trait := range splitTrimmed(value) {
		if isForbidden(trait) {
			trait = strings.TrimLeft(trait, "!")
			forbidden = append(forbidden, trait)
		} else {
			required = append(required, []string{trait})
		}
		empty = empty || trait == ""
	}
	if empty {
		form := "HW_CPU_X86_VMX,CUSTOM_MAGIC"
		if allowForbidden {
			form = "HW_CPU_X86_VMX,!CUSTOM_MAGIC"
		}
		return nil, nil, badRequest(prefix+"Expected 'required' parameter value of the form: %s. "+
			"Got an empty trait in: %s", form, value)
	}
	if len(forbidden) > 0 && !allowForbidden {
		return nil, nil, badRequest(prefix+"Expected 'required' parameter value of the form: "+
			"HW_CPU_X86_VMX,CUSTOM_MAGIC. Got: %s", value)
	}
	return required, forbidden, nil
}

func setOf(names []string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, name := range names {
		set[name] = true
	}
	return set
}

func isForbidden(trait string) bool { return strings.HasPrefix(trait, "!") }

func splitTrimmed(value string) []string {
	parts := strings.Split(value, ",")
	for i := range parts {
		parts[i] = pythontext.TrimSpace(parts[i])
	}
	return parts
}

// required collects the required parameters of a group. Before microversion
// 1.39 only the last one counts.
func (q queryValues) required(suffix string, at version) (required [][]string, forbidden []string, err error) {
	return requiredTraits(q.all("required"+suffix), at)
}

func requiredTraits(values []string, at version) (required [][]string, forbidden []string, err error) {
	if at < 39 && len(values) > 1 {
		values = values[len(values)-1:]
	}
	for _, value := range values {
		some, others, err := parseTraits(value, at >= 22, at >= 39)
		if err != nil {
			return nil, nil, err
		}
		required, forbidden = append(required, some...), append(forbidden, others...)
	}
	return required, forbidden, nil
}

// memberOf collects the member_of parameters of a group.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/util.py#L470-L560
func (q queryValues) memberOf(suffix string, at version) (required [][]string, forbidden []string, err error) {
	return memberOfAggregates(q.all("member_of"+suffix), suffix, at)
}

func memberOfAggregates(
	values []string, suffix string, at version,
) (required [][]string, forbidden []string, err error) {
	if at < 24 && len(values) > 1 {
		return nil, nil, badRequest("Multiple member_of%s parameters are not supported", suffix)
	}
	for _, value := range values {
		aggregates, unwanted, err := parseMemberOf(value)
		if err != nil {
			return nil, nil, err
		}
		if !unwanted {
			required = append(required, aggregates)
			continue
		}
		if at < 32 {
			return nil, nil, badRequest(
				"Forbidden member_of%s parameters are not supported in the specified microversion", suffix)
		}
		forbidden = append(forbidden, aggregates...)
	}
	return required, forbidden, nil
}

func parseMemberOf(value string) (aggregates []string, unwanted bool, err error) {
	list, unwanted := strings.CutPrefix(value, "!")
	alternatives, several := strings.CutPrefix(list, "in:")
	if strings.Contains(value, ",") && !several {
		return nil, false, badRequest("Multiple values for 'member_of' must be prefixed with the "+
			"'in:' or '!in:' keyword using the valid microversion. Got: %s", value)
	}
	aggregates = []string{list}
	if several {
		aggregates = strings.Split(alternatives, ",")
	}
	for _, aggregate := range aggregates {
		if !uuids.IsLike(aggregate) {
			return nil, false, badRequest("Invalid query string parameters: Expected 'member_of' "+
				"parameter to contain valid UUID(s). Got: %s", aggregate)
		}
	}
	return aggregates, unwanted, nil
}

// candidateQuery reads the parameters of GET /allocation_candidates.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/lib.py
func (q queryValues) candidateQuery(at version) (app.CandidateQuery, error) {
	query := app.CandidateQuery{NestedAware: at >= 29}
	if err := q.requestWide(&query); err != nil {
		return query, err
	}
	if err := q.requestGroups(&query, at); err != nil {
		return query, err
	}
	check := checkOrphans
	if at >= 36 {
		check = checkSubtrees
	}
	if err := check(query); err != nil {
		return query, err
	}
	if at >= 22 {
		if err := checkForbidden(query.Groups); err != nil {
			return query, err
		}
	}
	granular := 0
	for _, group := range query.Groups {
		if group.Suffix != "" {
			granular++
		}
	}
	policies := q.all("group_policy")
	if granular > 1 && len(policies) == 0 {
		return query, badRequest(`The "group_policy" parameter is required when specifying ` +
			`more than one "resources{N}" parameter.`)
	}
	query.Isolate = len(policies) > 0 && policies[0] == "isolate"
	return query, nil
}

func (q queryValues) requestWide(query *app.CandidateQuery) error {
	if limits := q.all("limit"); len(limits) > 0 {
		canonical, _ := integers.Parse(limits[0])
		if limit, err := strconv.Atoi(canonical); err == nil {
			query.Limit = limit
		}
	}
	roots := q.all("root_required")
	if len(roots) > 1 {
		return badRequest("Query parameter 'root_required' may be specified only once.").coded(codeQueryDuplicateKey)
	}
	for _, value := range roots {
		required, forbidden, err := parseTraits(value, true, false)
		if err != nil {
			return err
		}
		query.RootRequired, query.RootForbidden = slices.Concat(required...), forbidden
		var conflicts []string
		unwanted := setOf(forbidden)
		for _, trait := range query.RootRequired {
			if unwanted[trait] {
				conflicts = append(conflicts, trait)
				delete(unwanted, trait)
			}
		}
		if len(conflicts) > 0 {
			return badRequest("Conflicting required and forbidden traits found in root_required: %s",
				strings.Join(conflicts, ", ")).coded(codeQueryBadValue)
		}
	}
	for _, value := range q.all("same_subtree") {
		suffixes := splitTrimmed(value)
		if slices.Contains(suffixes, "") {
			return badRequest("Empty string (unsuffixed group) can not be specified in `same_subtree` ").
				coded(codeQueryBadValue)
		}
		query.SameSubtrees = append(query.SameSubtrees, suffixes)
	}
	return nil
}

func (q queryValues) requestGroups(query *app.CandidateQuery, at version) error {
	pattern := numericGroupPattern
	if at >= 33 {
		pattern = textGroupPattern
	}
	positions := map[string]int{}
	byName := map[string][]string{}
	for _, entry := range q {
		byName[entry.name] = append(byName[entry.name], entry.value)
	}
	for _, entry := range q {
		match := pattern.FindStringSubmatch(entry.name)
		if match == nil {
			continue
		}
		suffix := match[2]
		index, known := positions[suffix]
		if !known {
			index = len(query.Groups)
			positions[suffix] = index
			query.Groups = append(query.Groups, app.RequestGroup{Suffix: suffix})
		}
		group, err := &query.Groups[index], error(nil)
		// The values of a repeated name are read together, once.
		values := byName[entry.name]
		delete(byName, entry.name)
		if values == nil && (match[1] == "required" || match[1] == "member_of") {
			continue
		}
		switch match[1] {
		case "resources":
			group.Resources, err = parseResources(entry.value)
		case "required":
			group.Required, group.ForbiddenTraits, err = requiredTraits(values, at)
		case "member_of":
			group.MemberOf, group.ForbiddenAggregates, err = memberOfAggregates(values, suffix, at)
		case "in_tree":
			group.InTree = pythontext.TrimSpace(entry.value)
			if !uuids.IsLike(group.InTree) {
				err = badRequest("Invalid query string parameters: Expected 'in_tree' "+
					"parameter to be a format of uuid. Got: %s", entry.value)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// checkOrphans requires resources in every group.
func checkOrphans(query app.CandidateQuery) error {
	var traits, aggregates []string
	resourceless := false
	for _, group := range query.Groups {
		if len(group.Resources) > 0 {
			continue
		}
		resourceless = true
		if len(group.Required) > 0 {
			traits = append(traits, "required"+group.Suffix)
		}
		if len(group.MemberOf) > 0 || len(group.ForbiddenAggregates) > 0 {
			aggregates = append(aggregates, "member_of"+group.Suffix)
		}
	}
	switch {
	case len(traits) > 0:
		return badRequest("All traits parameters must be associated with resources.  "+
			"Found the following orphaned traits keys: %s", strings.Join(traits, ", "))
	case len(aggregates) > 0:
		return badRequest("All member_of parameters must be associated with resources. "+
			"Found the following orphaned member_of keys: %s", strings.Join(aggregates, ", "))
	case resourceless:
		return badRequest("All request groups must specify resources.")
	case len(query.Groups) == 0:
		return badRequest("At least one request group (`resources` or `resources{$S}`) is required.")
	}
	return nil
}

// checkSubtrees lets a group without resources appear in a same_subtree.
func checkSubtrees(query app.CandidateQuery) error {
	listed := slices.Concat(query.SameSubtrees...)
	inSubtree, known := setOf(listed), map[string]bool{}
	var suffixes, resourceless, unlisted, unknown []any
	for _, group := range query.Groups {
		suffixes = append(suffixes, group.Suffix)
		known[group.Suffix] = true
		if len(group.Resources) > 0 {
			continue
		}
		resourceless = append(resourceless, group.Suffix)
		if !inSubtree[group.Suffix] {
			unlisted = append(unlisted, group.Suffix)
		}
	}
	for _, suffix := range listed {
		if !known[suffix] {
			known[suffix] = true
			unknown = append(unknown, suffix)
		}
	}
	switch {
	case len(resourceless) == len(query.Groups):
		return badRequest("There must be at least one resources or resources[$S] parameter.").
			coded(codeQueryMissingValue)
	case len(unlisted) > 0:
		return badRequest("Resourceless suffixed group request should be specified in `same_subtree` "+
			"query param: bad group(s) - %s.", repr(unlisted)).coded(codeQueryBadValue)
	case len(unknown) > 0:
		return badRequest("Real suffixes should be specified in `same_subtree`: %s not found in %s.",
			repr(unknown), repr(suffixes)).coded(codeQueryBadValue)
	}
	return nil
}

func checkForbidden(groups []app.RequestGroup) error {
	var conflicts []string
	for _, group := range groups {
		forbidden := setOf(group.ForbiddenTraits)
		for _, alternatives := range group.Required {
			if !slices.ContainsFunc(alternatives, func(trait string) bool {
				return !forbidden[trait]
			}) {
				conflicts = append(conflicts, "required"+group.Suffix+": ("+
					strings.Join(slices.Sorted(slices.Values(alternatives)), ", ")+")")
			}
		}
	}
	if len(conflicts) == 0 {
		return nil
	}
	slices.Sort(conflicts)
	return badRequest("Conflicting required and forbidden traits found in the following traits keys: %s",
		strings.Join(conflicts, ", "))
}
