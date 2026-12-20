package identity_test

import (
	_ "embed"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

// Fixtures are keystone/tests/unit/mapping_fixtures.py at
// f6ee80e153b7309b04bca598846431fe9c4a7249, serialized as JSON.
//
//go:embed testdata/keystone_mapping_fixtures.json
var keystoneMappingFixturesJSON []byte

type mappingFixtures map[string]any

func loadMappingFixtures(t *testing.T) mappingFixtures {
	t.Helper()
	var fixtures mappingFixtures
	require.NoError(t, json.Unmarshal(keystoneMappingFixturesJSON, &fixtures))
	return fixtures
}

func (f mappingFixtures) mapping(t *testing.T, name string) domain.Mapping {
	t.Helper()
	mapping, ok := f[name].(map[string]any)
	require.True(t, ok, name)
	return mappingWithRules(t, mapping["rules"])
}

func (f mappingFixtures) assertion(t *testing.T, name string) map[string]any {
	t.Helper()
	assertion, ok := f[name].(map[string]any)
	require.True(t, ok, name)
	return assertion
}

func mappingWithRules(t *testing.T, rules any) domain.Mapping {
	t.Helper()
	list, ok := rules.([]any)
	require.True(t, ok)
	return domain.Mapping{ID: "fake-mapping", Rules: list}
}

func rulesFromJSON(t *testing.T, version, document string) domain.Mapping {
	t.Helper()
	var rules []any
	require.NoError(t, json.Unmarshal([]byte(document), &rules))
	mapping := mappingWithRules(t, rules)
	mapping.SchemaVersion = version
	return mapping
}

func processFixture(t *testing.T, fixtures mappingFixtures, mapping, assertion string) (app.MappedProperties, error) {
	t.Helper()
	return app.ProcessMappingRules(fixtures.mapping(t, mapping), fixtures.assertion(t, assertion))
}

func requireMappedUser(t *testing.T, mapped app.MappedProperties, userType string) {
	t.Helper()
	require.NotNil(t, mapped.User)
	require.Equal(t, userType, mapped.User["type"])
}

func groupNames(mapped app.MappedProperties) []any {
	names := make([]any, len(mapped.GroupNames))
	for i, group := range mapped.GroupNames {
		names[i] = group.(map[string]any)["name"]
	}
	return names
}

func TestMappingRulesKeystoneEngineCases(t *testing.T) {
	fixtures := loadMappingFixtures(t)
	developerDomain := map[string]any{"id": fixtures["DEVELOPER_GROUP_DOMAIN_ID"]}

	t.Run("any_one_of and direct mapping", func(t *testing.T) {
		assertion := fixtures.assertion(t, "ADMIN_ASSERTION")

		mapped, err := processFixture(t, fixtures, "MAPPING_LARGE", "ADMIN_ASSERTION")

		require.NoError(t, err)
		assert.Contains(t, mapped.GroupIDs, fixtures["EMPLOYEE_GROUP_ID"])
		assert.Equal(t, assertion["FirstName"].(string)+" "+assertion["LastName"].(string), mapped.User["name"])
	})

	for name, test := range map[string]struct {
		mapping, assertion, group string
	}{
		"regex many groups":            {"MAPPING_TESTER_REGEX", "TESTER_ASSERTION", "TESTER_GROUP_ID"},
		"any_one_of many rules":        {"MAPPING_SMALL", "CONTRACTOR_ASSERTION", "CONTRACTOR_GROUP_ID"},
		"not_any_of many rules":        {"MAPPING_SMALL", "EMPLOYEE_ASSERTION", "EMPLOYEE_GROUP_ID"},
		"not_any_of regex verify pass": {"MAPPING_DEVELOPER_REGEX", "DEVELOPER_ASSERTION", "DEVELOPER_GROUP_ID"},
	} {
		t.Run(name, func(t *testing.T) {
			mapped, err := processFixture(t, fixtures, test.mapping, test.assertion)

			require.NoError(t, err)
			requireMappedUser(t, mapped, "ephemeral")
			assert.Equal(t, fixtures.assertion(t, test.assertion)["UserName"], mapped.User["name"])
			assert.Contains(t, mapped.GroupIDs, fixtures[test.group])
		})
	}

	t.Run("not_any_of and direct mapping", func(t *testing.T) {
		mapped, err := processFixture(t, fixtures, "MAPPING_LARGE", "CUSTOMER_ASSERTION")

		require.NoError(t, err)
		requireMappedUser(t, mapped, "ephemeral")
		assert.Equal(t, fixtures.assertion(t, "CUSTOMER_ASSERTION")["UserName"], mapped.User["name"])
		assert.Equal(t, []any{}, mapped.GroupIDs)
	})

	for _, assertion := range []string{"TESTER_ASSERTION", "MALFORMED_TESTER_ASSERTION"} {
		t.Run("regex match and many groups "+assertion, func(t *testing.T) {
			mapped, err := processFixture(t, fixtures, "MAPPING_LARGE", assertion)

			require.NoError(t, err)
			requireMappedUser(t, mapped, "ephemeral")
			assert.Equal(t, fixtures.assertion(t, assertion)["UserName"], mapped.User["name"])
			assert.Contains(t, mapped.GroupIDs, fixtures["DEVELOPER_GROUP_ID"])
			assert.Contains(t, mapped.GroupIDs, fixtures["TESTER_GROUP_ID"])
		})
	}

	for name, test := range map[string]struct{ mapping, assertion string }{
		"no regex match":                   {"MAPPING_LARGE", "BAD_TESTER_ASSERTION"},
		"not_any_of regex verify fail":     {"MAPPING_DEVELOPER_REGEX", "BAD_DEVELOPER_ASSERTION"},
		"fails after discarding nonstring": {"MAPPING_SMALL", "CONTRACTOR_MALFORMED_ASSERTION"},
		"whitelist group missing domain":   {"MAPPING_GROUPS_WHITELIST_MISSING_DOMAIN", "EMPLOYEE_ASSERTION_MULTIPLE_GROUPS"},
		"blacklist group missing domain":   {"MAPPING_GROUPS_BLACKLIST_MISSING_DOMAIN", "EMPLOYEE_ASSERTION_MULTIPLE_GROUPS"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := processFixture(t, fixtures, test.mapping, test.assertion)

			var invalid app.ValidationError
			assert.ErrorAs(t, err, &invalid)
		})
	}

	t.Run("type not in assertion", func(t *testing.T) {
		_, err := app.ProcessMappingRules(fixtures.mapping(t, "MAPPING_GROUPS_WHITELIST_PASS_THROUGH"),
			map[string]any{"0f3d8d9f": "e1b2c3"})

		assert.Equal(t, app.ValidationError{Message: "Could not map any federated user properties to identity " +
			"values. Check debug logs or the mapping used for additional details."}, err)
	})

	t.Run("remote direct mapping that does not exist", func(t *testing.T) {
		_, err := processFixture(t, fixtures, "MAPPING_DIRECT_MAPPING_THROUGH_KEYWORD", "CUSTOMER_ASSERTION")

		assert.ErrorIs(t, err, app.ErrUnexpected)
	})

	t.Run("regex blacklist", func(t *testing.T) {
		mapped, err := processFixture(t, fixtures, "MAPPING_GROUPS_BLACKLIST_REGEX", "EMPLOYEE_PARTTIME_ASSERTION")

		require.NoError(t, err)
		assert.Equal(t, app.MappedProperties{
			User: map[string]any{"type": "ephemeral"}, Projects: []any{}, GroupIDs: []any{},
			GroupNames: []any{map[string]any{"name": "Manager", "domain": map[string]any{"id": fixtures["FEDERATED_DOMAIN"]}}},
		}, mapped)
	})

	t.Run("regex whitelist", func(t *testing.T) {
		mapped, err := processFixture(t, fixtures, "MAPPING_GROUPS_WHITELIST_REGEX", "EMPLOYEE_PARTTIME_ASSERTION")

		require.NoError(t, err)
		federated := map[string]any{"id": fixtures["FEDERATED_DOMAIN"]}
		assert.Equal(t, app.MappedProperties{
			User: map[string]any{"type": "ephemeral"}, Projects: []any{}, GroupIDs: []any{},
			GroupNames: []any{
				map[string]any{"name": "Employee", "domain": federated},
				map[string]any{"name": "PartTimeEmployee", "domain": federated},
			},
		}, mapped)
	})

	t.Run("returns group names", func(t *testing.T) {
		mapped, err := processFixture(t, fixtures, "MAPPING_GROUP_NAMES", "EMPLOYEE_ASSERTION")

		require.NoError(t, err)
		requireMappedUser(t, mapped, "ephemeral")
		developer := map[string]any{"name": fixtures["DEVELOPER_GROUP_NAME"],
			"domain": map[string]any{"name": fixtures["DEVELOPER_GROUP_DOMAIN_NAME"]}}
		assert.Equal(t, []any{
			developer, developer,
			map[string]any{"name": fixtures["TESTER_GROUP_NAME"], "domain": developerDomain},
		}, mapped.GroupNames)
	})

	for name, test := range map[string]struct {
		mapping string
		groups  []any
	}{
		"whitelist and direct groups mapping":           {"MAPPING_GROUPS_WHITELIST", []any{"Developer", "Contractor"}},
		"blacklist and direct groups mapping":           {"MAPPING_GROUPS_BLACKLIST", []any{"Contractor"}},
		"blacklist and direct groups mapping multiples": {"MAPPING_GROUPS_BLACKLIST_MULTIPLES", []any{"Contractor"}},
	} {
		t.Run(name, func(t *testing.T) {
			mapped, err := processFixture(t, fixtures, test.mapping, "EMPLOYEE_ASSERTION_MULTIPLE_GROUPS")

			require.NoError(t, err)
			expected := make([]any, len(test.groups))
			for i, group := range test.groups {
				expected[i] = map[string]any{"name": group, "domain": developerDomain}
			}
			assert.ElementsMatch(t, expected, mapped.GroupNames)
			assert.Equal(t, "tbo", mapped.User["name"])
			assert.Equal(t, []any{}, mapped.GroupIDs)
		})
	}

	t.Run("no groups allowed", func(t *testing.T) {
		mapped, err := processFixture(t, fixtures, "MAPPING_GROUPS_WHITELIST", "EMPLOYEE_ASSERTION")

		require.NoError(t, err)
		assert.Equal(t, []any{}, mapped.GroupNames)
		assert.Equal(t, []any{}, mapped.GroupIDs)
		assert.Equal(t, "tbo", mapped.User["name"])
	})

	for name, test := range map[string]struct {
		mapping, assertion, userType string
		userDomain                   any
	}{
		"federated domain specified":          {"MAPPING_EPHEMERAL_USER", "EMPLOYEE_ASSERTION", "ephemeral", nil},
		"ephemeral domain to ephemeral users": {"MAPPING_EPHEMERAL_USER_LOCAL_DOMAIN", "CONTRACTOR_ASSERTION", "ephemeral", nil},
		"local user local domain": {"MAPPING_LOCAL_USER_LOCAL_DOMAIN", "CONTRACTOR_ASSERTION", "local",
			map[string]any{"id": fixtures["LOCAL_DOMAIN"]}},
	} {
		t.Run(name, func(t *testing.T) {
			mapped, err := processFixture(t, fixtures, test.mapping, test.assertion)

			require.NoError(t, err)
			requireMappedUser(t, mapped, test.userType)
			if test.userDomain != nil {
				assert.Equal(t, test.userDomain, mapped.User["domain"])
			}
		})
	}

	for name, test := range map[string]struct {
		assertion string
		user      map[string]any
	}{
		"user identification name":    {"CONTRACTOR_ASSERTION", map[string]any{"name": "jsmith", "type": "ephemeral"}},
		"user identification id":      {"ADMIN_ASSERTION", map[string]any{"id": "bob", "type": "ephemeral"}},
		"user identification id name": {"CUSTOMER_ASSERTION", map[string]any{"id": "abc123@example.com", "name": "bwilliams", "domain": map[string]any{"id": "federated"}, "type": "ephemeral"}},
		"user identification federated domain": {"EMPLOYEE_ASSERTION", map[string]any{"id": "abc123@example.com", "name": "tbo",
			"domain": map[string]any{"id": "federated"}, "type": "ephemeral"}},
	} {
		t.Run(name, func(t *testing.T) {
			mapped, err := processFixture(t, fixtures, "MAPPING_USER_IDS", test.assertion)

			require.NoError(t, err)
			assert.Equal(t, test.user, mapped.User)
		})
	}

	t.Run("whitelist pass through", func(t *testing.T) {
		mapped, err := processFixture(t, fixtures, "MAPPING_GROUPS_WHITELIST_PASS_THROUGH", "DEVELOPER_ASSERTION")

		require.NoError(t, err)
		requireMappedUser(t, mapped, "ephemeral")
		assert.Equal(t, "developacct", mapped.User["name"])
		assert.Equal(t, "Developer", groupNames(mapped)[0])
	})

	for name, test := range map[string]struct{ assertion, group string }{
		"groups mapping only one group":           {"GROUPS_ASSERTION_ONLY_ONE_GROUP", "ALL USERS"},
		"groups mapping only one numerical group": {"GROUPS_ASSERTION_ONLY_ONE_NUMERICAL_GROUP", "1234"},
	} {
		t.Run(name, func(t *testing.T) {
			mapped, err := processFixture(t, fixtures, "MAPPING_GROUPS_WITH_EMAIL", test.assertion)

			require.NoError(t, err)
			assert.Equal(t, "jsmith", mapped.User["name"])
			assert.Equal(t, "jill@example.com", mapped.User["email"])
			assert.Equal(t, test.group, groupNames(mapped)[0])
		})
	}

	for name, test := range map[string]struct {
		mapping, assertion string
		ids                []any
	}{
		"group ids whitelist":      {"MAPPING_GROUPS_IDS_WHITELIST", "GROUP_IDS_ASSERTION", []any{"abc123", "ghi789", "klm012"}},
		"group ids blacklist":      {"MAPPING_GROUPS_IDS_BLACKLIST", "GROUP_IDS_ASSERTION", []any{"abc123", "ghi789", "klm012"}},
		"group ids only one group": {"MAPPING_GROUPS_IDS_WHITELIST", "GROUP_IDS_ASSERTION_ONLY_ONE_GROUP", []any{"210mlk", "321cba"}},
	} {
		t.Run(name, func(t *testing.T) {
			mapped, err := processFixture(t, fixtures, test.mapping, test.assertion)

			require.NoError(t, err)
			assert.Equal(t, "opilotte", mapped.User["name"])
			assert.Equal(t, []any{}, mapped.GroupNames)
			assert.ElementsMatch(t, test.ids, mapped.GroupIDs)
		})
	}

	t.Run("mapping projects", func(t *testing.T) {
		mapped, err := processFixture(t, fixtures, "MAPPING_PROJECTS", "EMPLOYEE_ASSERTION")

		require.NoError(t, err)
		requireMappedUser(t, mapped, "ephemeral")
		username := fixtures.assertion(t, "EMPLOYEE_ASSERTION")["UserName"]
		assert.Equal(t, username, mapped.User["name"])
		assert.Equal(t, []any{
			map[string]any{"name": "Production", "roles": []any{map[string]any{"name": "observer"}}},
			map[string]any{"name": "Staging", "roles": []any{map[string]any{"name": "member"}}},
			map[string]any{"name": "Project for " + username.(string), "roles": []any{map[string]any{"name": "admin"}}},
		}, mapped.Projects)
	})

	t.Run("groups and domain", func(t *testing.T) {
		mapped, err := processFixture(t, fixtures, "MAPPING_GROUPS_DOMAIN_OF_USER", "GROUPS_DOMAIN_ASSERTION")

		require.NoError(t, err)
		requireMappedUser(t, mapped, "ephemeral")
		assert.Equal(t, "bwilliams", mapped.User["name"])
		assert.Equal(t, []any{
			map[string]any{"name": "group1", "domain": map[string]any{"name": "xxx"}},
			map[string]any{"name": "group2", "domain": map[string]any{"name": "yyy"}},
		}, mapped.GroupNames)
		assert.Equal(t, []any{}, mapped.GroupIDs)
	})
}

func TestMappingRulesKeystoneLocalsSquash(t *testing.T) {
	assertion := map[string]any{"idp_username": "a_user"}
	split := rulesFromJSON(t, "", `[{"local": [{"user": {"name": "{0}"}}, {"group": {"id": "d34db33f"}}],
		"remote": [{"type": "idp_username"}]}]`)
	combined := rulesFromJSON(t, "", `[{"local": [{"user": {"name": "{0}"}, "group": {"id": "d34db33f"}}],
		"remote": [{"type": "idp_username"}]}]`)
	duplicate := rulesFromJSON(t, "", `[{"local": [{"user": {"name": "test_{0}"}}, {"user": {"name": "{0}"}}],
		"remote": [{"type": "idp_username"}]}]`)

	mappedSplit, splitErr := app.ProcessMappingRules(split, assertion)
	mappedCombined, combinedErr := app.ProcessMappingRules(combined, assertion)
	mappedDuplicate, duplicateErr := app.ProcessMappingRules(duplicate, assertion)

	require.NoError(t, splitErr)
	require.NoError(t, combinedErr)
	require.NoError(t, duplicateErr)
	assert.Equal(t, app.MappedProperties{
		User: map[string]any{"name": "a_user", "type": "ephemeral"}, Projects: []any{},
		GroupIDs: []any{"d34db33f"}, GroupNames: []any{},
	}, mappedSplit)
	assert.Equal(t, mappedSplit, mappedCombined)
	assert.Equal(t, app.MappedProperties{
		User: map[string]any{"name": "test_a_user", "type": "ephemeral"}, Projects: []any{},
		GroupIDs: []any{}, GroupNames: []any{},
	}, mappedDuplicate)
}

func TestMappingRulesSchemaVersionDomains(t *testing.T) {
	rules := `[{"local": [{"user": {"name": "{0}"}, "domain": {"name": "mapped"}},
		{"projects": [{"name": "p", "roles": []}, {"name": "q", "roles": [], "domain": {"id": "own"}}],
		 "domain": {"id": "last"}}], "remote": [{"type": "u"}]}]`
	assertion := map[string]any{"u": "bob"}

	v1, v1Err := app.ProcessMappingRules(rulesFromJSON(t, "1.0", rules), assertion)
	v2, v2Err := app.ProcessMappingRules(rulesFromJSON(t, "2.0", rules), assertion)

	require.NoError(t, v1Err)
	require.NoError(t, v2Err)
	assert.Equal(t, map[string]any{"name": "bob", "type": "ephemeral"}, v1.User)
	assert.Equal(t, []any{
		map[string]any{"name": "p", "roles": []any{}},
		map[string]any{"name": "q", "roles": []any{}, "domain": map[string]any{"id": "own"}},
	}, v1.Projects)
	assert.Equal(t, map[string]any{"name": "bob", "type": "ephemeral", "domain": map[string]any{"id": "last"}}, v2.User)
	assert.Equal(t, []any{
		map[string]any{"name": "p", "roles": []any{}, "domain": map[string]any{"id": "last"}},
		map[string]any{"name": "q", "roles": []any{}, "domain": map[string]any{"id": "own"}},
	}, v2.Projects)
}

func TestMappingRulesProjectsJSON(t *testing.T) {
	assertion := map[string]any{
		"u": "bob",
		"p": `[{"name": "p1", "roles": [{"name": "reader"}]}, {"name": "p2", "roles": [], "domain": {"id": "x"}}]`,
	}

	t.Run("loads projects", func(t *testing.T) {
		mapping := rulesFromJSON(t, "3.0", `[{"local": [{"user": {"name": "{0}"},
			"projects": [{"name": "static", "roles": []}], "projects_json": "{1}", "domain": {"id": "d"}}],
			"remote": [{"type": "u"}, {"type": "p"}]}]`)

		mapped, err := app.ProcessMappingRules(mapping, assertion)

		require.NoError(t, err)
		assert.Equal(t, []any{
			map[string]any{"name": "static", "roles": []any{}, "domain": map[string]any{"id": "d"}},
			map[string]any{"name": "p1", "roles": []any{map[string]any{"name": "reader"}}, "domain": map[string]any{"id": "d"}},
			map[string]any{"name": "p2", "roles": []any{}, "domain": map[string]any{"id": "x"}},
		}, mapped.Projects)
	})

	t.Run("rejects a rule outside the index pattern", func(t *testing.T) {
		mapping := rulesFromJSON(t, "3.0", `[{"local": [{"projects_json": "x{1}"}],
			"remote": [{"type": "u"}, {"type": "p"}]}]`)

		_, err := app.ProcessMappingRules(mapping, assertion)

		assert.Equal(t, app.ValidationError{Message: `The rule [x{1}] for key [projects_json] does not match ` +
			`the expected pattern [\{?(\d+)\}?].`}, err)
	})

	for name, test := range map[string]struct {
		document string
		messages string
	}{
		"object instead of array": {`{"name": "p", "roles": []}`, "{'name': 'p', 'roles': []} is not of type 'array'\n"},
		"wrong member types": {`[{"name": 1, "roles": "x", "extra": true}]`,
			"'x' is not of type 'array'\n1 is not of type 'string'\n" +
				"Additional properties are not allowed ('extra' was unexpected)\n"},
		"missing members": {`[{"domain": {"id": 5, "x": 1, "w": null}, "roles": [{}]}]`,
			"'name' is a required property\n'name' is a required property\n5 is not of type 'string'\n" +
				"Additional properties are not allowed ('w', 'x' were unexpected)\n"},
		"scalar items": {`[1.0, 1e20, true, null, "it's"]`,
			"\"it's\" is not of type 'object'\n1.0 is not of type 'object'\n1e+20 is not of type 'object'\n" +
				"None is not of type 'object'\nTrue is not of type 'object'\n"},
	} {
		t.Run(name, func(t *testing.T) {
			mapping := rulesFromJSON(t, "3.0", `[{"local": [{"projects_json": "{0}"}], "remote": [{"type": "p"}]}]`)

			_, err := app.ProcessMappingRules(mapping, map[string]any{"p": test.document})

			assert.Equal(t, app.ValidationError{Message: test.messages}, err)
		})
	}
}

func TestMappingRulesPythonFormatting(t *testing.T) {
	assertion := map[string]any{"u": "bob", "g": "a;it's;b\"q;c\\d;é\x01", "w": "와이드"}
	for template, expected := range map[string]string{
		"{{0}} {0}!":   "{0} bob!",
		"{0!r}":        "'bob'",
		"[{0:*^7}]":    "[**bob**]",
		"[{0:05}]":     "[bob00]",
		"[{0:.1}]":     "[b]",
		"{1}":          `['a', "it's", 'b"q', 'c\\d', 'é\x01']`,
		"[{2:>5}]":     "[  와이드]",
		"{0!r:>9}|{0}": "    'bob'|bob",
	} {
		t.Run(template, func(t *testing.T) {
			mapping := rulesFromJSON(t, "1.0", `[{"local": [{"user": {"name": `+jsonString(t, template)+`}}],
				"remote": [{"type": "u"}, {"type": "g"}, {"type": "w"}]}]`)

			mapped, err := app.ProcessMappingRules(mapping, assertion)

			require.NoError(t, err)
			assert.Equal(t, expected, mapped.User["name"])
		})
	}
	for _, template := range []string{"a}b", "{name}", "{0[0]}", "{0:+5}", "{0!x}", "{3}", "{} {0}"} {
		t.Run("rejects "+template, func(t *testing.T) {
			mapping := rulesFromJSON(t, "1.0", `[{"local": [{"user": {"name": `+jsonString(t, template)+`}}],
				"remote": [{"type": "u"}]}]`)

			_, err := app.ProcessMappingRules(mapping, assertion)

			assert.ErrorIs(t, err, app.ErrUnexpected)
		})
	}
}

func TestMappingRulesGroupLiterals(t *testing.T) {
	assertion := map[string]any{"u": "bob", "g": "a;it's;b\"q;c\\d;é\x01", "n": "[1, 2]"}
	process := func(t *testing.T, local string, remote string) (app.MappedProperties, error) {
		t.Helper()
		return app.ProcessMappingRules(rulesFromJSON(t, "1.0",
			`[{"local": [`+local+`], "remote": [`+remote+`]}]`), assertion)
	}

	t.Run("round trips quoted group names", func(t *testing.T) {
		mapped, err := process(t, `{"groups": "{0}", "domain": {"id": "d"}}`, `{"type": "g"}`)

		require.NoError(t, err)
		assert.Equal(t, []any{"a", "it's", `b"q`, `c\d`, "é\x01"}, groupNames(mapped))
	})

	t.Run("keeps literal list values", func(t *testing.T) {
		mapped, err := process(t, `{"group_ids": "{0}"}, {"user": {"name": "n"}}`, `{"type": "n"}`)

		require.NoError(t, err)
		assert.Equal(t, []any{json.Number("1"), json.Number("2")}, mapped.GroupIDs)
	})

	t.Run("reports a missing group domain", func(t *testing.T) {
		_, err := process(t, `{"groups": "{0}"}`, `{"type": "u"}`)

		assert.Equal(t, app.ValidationError{Message: "Invalid rule: {'groups': 'bob'}. " +
			"Both 'groups' and 'domain' keywords must be specified."}, err)
	})

	t.Run("repeats accumulated group names", func(t *testing.T) {
		mapped, err := process(t, `{"group": {"name": "g{0}", "domain": {"id": "d1"}}},
			{"group": {"name": "h", "domain": {"name": "n"}}}`, `{"type": "u"}`)

		require.NoError(t, err)
		assert.Equal(t, []any{"gbob", "gbob", "h"}, groupNames(mapped))
	})

	t.Run("rejects an unsupported user type", func(t *testing.T) {
		_, err := process(t, `{"user": {"name": "{0}", "type": "x{0}"}}`, `{"type": "u"}`)

		assert.Equal(t, app.ValidationError{Message: "User type xbob not supported"}, err)
	})
}

func TestMappingRulesRequirementFilters(t *testing.T) {
	process := func(t *testing.T, remote string, values string) (app.MappedProperties, error) {
		t.Helper()
		return app.ProcessMappingRules(rulesFromJSON(t, "1.0",
			`[{"local": [{"user": {"name": "{0}"}}], "remote": [`+remote+`]}]`), map[string]any{"g": values})
	}

	for name, test := range map[string]struct {
		remote, values, user string
	}{
		"regex blacklist removes duplicates":   {`{"type": "g", "blacklist": ["^a"], "regex": true}`, "a;ab;c;c", "c"},
		"regex whitelist keeps duplicates":     {`{"type": "g", "whitelist": ["^a"], "regex": true}`, "a;ab;a;c", "['a', 'ab', 'a']"},
		"whitelist removes everything":         {`{"type": "g", "whitelist": ["z"]}`, "a;b", "[]"},
		"string any_one_of matches characters": {`{"type": "g", "any_one_of": "abc"}, {"type": "g"}`, "b", "b"},
	} {
		t.Run(name, func(t *testing.T) {
			mapped, err := process(t, test.remote, test.values)

			require.NoError(t, err)
			assert.Equal(t, test.user, mapped.User["name"])
		})
	}

	for name, remote := range map[string]string{
		"invalid regex":           `{"type": "g", "any_one_of": ["("], "regex": true}`,
		"non-string regex":        `{"type": "g", "any_one_of": [5, "a"], "regex": true}`,
		"unhashable allowed item": `{"type": "g", "any_one_of": [["a"]]}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := process(t, remote, "a")

			assert.ErrorIs(t, err, app.ErrUnexpected)
		})
	}

	t.Run("unknown schema version", func(t *testing.T) {
		mapping := rulesFromJSON(t, "9.9", `[{"local": [{"user": {"name": "{0}"}}], "remote": [{"type": "g"}]}]`)

		_, err := app.ProcessMappingRules(mapping, map[string]any{"g": "a"})

		assert.ErrorIs(t, err, app.ErrUnexpected)
	})
}

func jsonString(t *testing.T, value string) string {
	t.Helper()
	data, err := json.Marshal(value)
	require.NoError(t, err)
	return string(data)
}
