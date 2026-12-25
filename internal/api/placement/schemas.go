package placement

import (
	"regexp"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/placement"
)

// The schemas follow the order of the keywords in Placement's.
//
// https://github.com/openstack/placement/tree/0f8123b47fc6948164ada868907497d12da890fb/placement/schemas

const (
	numericSuffix = `[1-9][0-9]*`
	textSuffix    = `[a-zA-Z0-9_-]{1,64}`
)

var (
	uuidKey             = regexp.MustCompile(`^[0-9a-fA-F-]{36}\n?$`)
	upperName           = regexp.MustCompile(`^[A-Z0-9_]+\n?$`)
	customName          = regexp.MustCompile(`^CUSTOM_[A-Z0-9_]+\n?$`)
	consumerTypeFilter  = regexp.MustCompile(`^[A-Z0-9_]+\n?$|^all|^unknown\n?$`)
	limitPattern        = regexp.MustCompile(`^[1-9][0-9]*\n?$`)
	mappingSuffix       = regexp.MustCompile(textSuffix)
	numericGroupPattern = regexp.MustCompile(`^(resources|required|member_of|in_tree)(` + numericSuffix + `)?\n?$`)
	textGroupPattern    = regexp.MustCompile(`^(resources|required|member_of|in_tree)(` + textSuffix + `)?\n?$`)
)

var (
	text         = schema{typed("string")}
	bodyUUID     = schema{typed("string"), uuidFormat}
	whole        = schema{typed("integer")}
	wholeOrNull  = schema{typed("integer", "null"), {name: "additionalProperties", value: false}}
	ownerID      = schema{typed("string"), atLeast("minLength", 1), maxLength(255)}
	providerName = schema{typed("string"), maxLength(200)}
)

func providerSchema(at version, creating bool) schema {
	entries := []property{{"name", providerName}}
	if creating {
		entries = append(entries, property{"uuid", bodyUUID})
	}
	if at >= 14 {
		entries = append(entries, property{"parent_provider_uuid", schema{uuidOrNull}})
	}
	return record(entries, "name")
}

// record is a closed object whose schema lists its required keys first.
func record(entries []property, needed ...string) schema {
	return schema{typed("object"), properties(entries...), required(needed...), closed(namesOf(entries))}
}

func namesOf(entries []property) []string {
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.name
	}
	return names
}

func providersQuery(at version) schema {
	entries := []property{{"name", text}, {"uuid", schema{typed("string"), dashedUUIDFormat}}}
	for _, added := range []struct {
		since version
		property
	}{
		{3, property{"member_of", text}},
		{4, property{"resources", text}},
		{14, property{"in_tree", schema{typed("string"), dashedUUIDFormat}}},
		{18, property{"required", text}},
	} {
		if at >= added.since {
			entries = append(entries, added.property)
		}
	}
	return record(entries)
}

func inventoryEntries() []property {
	amount := func(least int) schema {
		return schema{typed("integer"), maximum(domain.MaxInt, domain.MaxInt, "2147483647"), minimum(least)}
	}
	return []property{
		{"resource_provider_generation", whole},
		{"total", amount(1)},
		{"reserved", amount(0)},
		{"min_unit", amount(1)},
		{"max_unit", amount(1)},
		{"step_size", amount(1)},
		{"allocation_ratio", schema{typed("number"), maximum(3.40282e+38, 3.40282e+38, "3.40282e+38")}},
	}
}

var (
	updateInventorySchema = record(inventoryEntries(), "total", "resource_provider_generation")
	createInventorySchema = record(
		append(inventoryEntries(), property{"resource_class", schema{typed("string"), matches(upperName)}}),
		"total", "resource_class")
	setInventoriesSchema = record([]property{
		{"resource_provider_generation", whole},
		{"inventories", schema{typed("object"), patterned(upperName, record(inventoryEntries(), "total"))}},
	}, "resource_provider_generation", "inventories")

	aggregateList       = schema{typed("array"), items(bodyUUID), uniqueItems}
	setAggregatesSchema = record([]property{
		{"aggregates", aggregateList}, {"resource_provider_generation", whole},
	}, "aggregates", "resource_provider_generation")

	traitName       = schema{typed("string"), atLeast("minLength", 1), maxLength(255)}
	customTrait     = append(slices.Clone(traitName), matches(customName))
	setTraitsSchema = record([]property{
		{"traits", schema{typed("array"), items(traitName)}}, {"resource_provider_generation", whole},
	}, "traits", "resource_provider_generation")
	traitsQuery = record([]property{{"name", text}, {"associated", text}})

	resourceClassSchema = record([]property{
		{"name", schema{typed("string"), matches(customName), maxLength(255)}},
	}, "name")
)

func usagesQuery(at version) schema {
	entries := []property{{"project_id", ownerID}, {"user_id", ownerID}}
	if at >= 38 {
		entries = append(entries, property{
			"consumer_type", schema{typed("string"), matches(consumerTypeFilter), atLeast("minLength", 1), maxLength(255)},
		})
	}
	return record(entries, "project_id")
}

var requestedResources = schema{
	typed("object"), atLeast("minProperties", 1),
	patterned(upperName, schema{typed("integer"), minimum(1)}),
	closed(nil, upperName),
}

// consumerSchema describes what one consumer is to hold.
func consumerSchema(at version, mayBeEmpty bool) schema {
	if at < 12 {
		entries := []property{{"allocations", schema{typed("array"), atLeast("minItems", 1), items(schema{
			typed("object"),
			properties(
				property{"resource_provider", schema{
					typed("object"), properties(property{"uuid", bodyUUID}), closed([]string{"uuid"}), required("uuid"),
				}},
				property{"resources", requestedResources},
			),
			required("resource_provider", "resources"),
			closed([]string{"resource_provider", "resources"}),
		})}}}
		needed := []string{"allocations"}
		if at >= 8 {
			entries = append(entries, property{"project_id", ownerID}, property{"user_id", ownerID})
			needed = append(needed, "project_id", "user_id")
		}
		return record(entries, needed...)
	}
	allocations := schema{
		typed("object"), atLeast("minProperties", 1),
		patterned(uuidKey, record([]property{{"generation", whole}, {"resources", requestedResources}}, "resources")),
		closed(nil, uuidKey),
	}
	if mayBeEmpty {
		allocations[1] = atLeast("minProperties", 0)
	}
	entries := []property{{"allocations", allocations}, {"project_id", ownerID}, {"user_id", ownerID}}
	needed := []string{"allocations", "project_id", "user_id"}
	if at >= 28 {
		entries = append(entries, property{"consumer_generation", wholeOrNull})
		needed = append(needed, "consumer_generation")
	}
	if at >= 34 {
		entries = append(entries, property{"mappings", schema{
			typed("object"), atLeast("minProperties", 1),
			patterned(mappingSuffix, schema{typed("array"), atLeast("minItems", 1), items(bodyUUID)}),
		}})
	}
	if at >= 38 {
		entries = append(entries, property{
			"consumer_type", schema{typed("string"), matches(upperName), atLeast("minLength", 1), maxLength(255)},
		})
		needed = append(needed, "consumer_type")
	}
	return schema{typed("object"), properties(entries...), closed(namesOf(entries)), required(needed...)}
}

func setAllocationsSchema(at version) schema { return consumerSchema(at, at >= 28) }

func manageAllocationsSchema(at version) schema {
	return schema{
		typed("object"), atLeast("minProperties", 1), closed(nil, uuidKey), patterned(uuidKey, consumerSchema(at, true)),
	}
}

func reshapeSchema(at version) schema {
	allocations := manageAllocationsSchema(at)
	allocations[1] = atLeast("minProperties", 0)
	return record([]property{
		{"inventories", schema{
			typed("object"), patterned(uuidKey, setInventoriesSchema), atLeast("minProperties", 1), closed(nil, uuidKey),
		}},
		{"allocations", allocations},
	}, "inventories", "allocations")
}

// candidatesQuery describes the parameters of GET /allocation_candidates.
func candidatesQuery(at version) schema {
	limit := property{"limit", schema{typed("integer", "string"), matches(limitPattern), minimum(1), atLeast("minLength", 1)}}
	if at < 25 {
		entries := []property{{"resources", text}}
		if at >= 16 {
			entries = append(entries, limit)
		}
		if at >= 17 {
			entries = append(entries, property{"required", schema{typedList("string")}})
		}
		if at >= 21 {
			entries = append(entries, property{"member_of", schema{typedList("string")}})
		}
		return record(entries, "resources")
	}
	entries := []property{limit, {"group_policy", schema{typed("string"), oneOf("none", "isolate")}}}
	if at >= 35 {
		entries = append(entries, property{"root_required", schema{typedList("string")}})
	}
	if at >= 36 {
		entries = append(entries, property{"same_subtree", schema{typedList("string")}})
	}
	keys, suffix := []string{"resources", "required", "member_of"}, numericSuffix
	if at >= 31 {
		keys = append(keys, "in_tree")
	}
	if at >= 33 {
		suffix = textSuffix
	}
	patterns := make([]*regexp.Regexp, len(keys))
	for i, key := range keys {
		patterns[i] = regexp.MustCompile("^" + key + "(" + suffix + `)?\n?$`)
	}
	return schema{
		typed("object"), properties(entries...), closed(namesOf(entries), patterns...), patternedText(patterns),
	}
}
