package identity

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPrefersJSONHome(t *testing.T) {
	for _, test := range []struct {
		accept string
		home   bool
	}{
		{"", false},
		{"application/json", false},
		{"application/json-home", true},
		{"application/json, application/json-home", false},
		{"application/json-home, application/json", false},
		{"application/json-home, application/json;q=0.5", true},
		{"unknown-media-type", false},
		{"*/*", false},
		{"application/*", false},
		{"application/json-home, */*;q=0.5", true},
		{"*/*;q=0.5, application/json-home;q=0.4", false},
		{"application/json;q=0, application/json-home", true},
		{"application/json;q=0, */*", true},
		{"application/json-home;q=2", false},
		{`application/json-home;q="0.5"`, true},
		{"APPLICATION/JSON-HOME", true},
		{"application/json-home;charset=utf-8", false},
		{"application/json-home;charset=utf-8, application/*;q=0.9", false},
		{"text/html, application/json-home;q=0.1", true},
	} {
		t.Run(test.accept, func(t *testing.T) {
			preferred := prefersJSONHome(test.accept)

			assert.Equal(t, test.home, preferred)
		})
	}
}

func TestJSONHomeAdvertisesRegisteredRoutes(t *testing.T) {
	router := chi.NewRouter()
	Register(router, nil, nil, nil)
	registered := map[string][]string{}
	require.NoError(t, chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		registered[normalizeRoute(route)] = append(registered[normalizeRoute(route)], method)
		return nil
	}))
	var document struct {
		Resources map[string]struct {
			Href         string            `json:"href"`
			HrefTemplate string            `json:"href-template"`
			HrefVars     map[string]string `json:"href-vars"`
		} `json:"resources"`
	}

	require.NoError(t, json.Unmarshal(jsonHomeV3, &document))

	assert.Len(t, document.Resources, 115)
	for relation, resource := range document.Resources {
		path := resource.Href + resource.HrefTemplate
		for _, name := range regexp.MustCompile(`\{(\w+)\}`).FindAllStringSubmatch(path, -1) {
			assert.Contains(t, resource.HrefVars, name[1], relation)
		}
		assert.NotEmpty(t, registered[normalizeRoute(identityPath+path)], "%s %s", relation, path)
	}
}

func TestJSONHomeRootPrefixesVersion(t *testing.T) {
	var v3, root map[string]map[string]map[string]any
	require.NoError(t, json.Unmarshal(jsonHomeV3, &v3))
	require.NoError(t, json.Unmarshal(jsonHomeRoot, &root))

	require.Len(t, root["resources"], len(v3["resources"]))
	for relation, resource := range v3["resources"] {
		for _, key := range []string{"href", "href-template"} {
			if value, ok := resource[key].(string); ok {
				assert.Equal(t, "/v3"+value, root["resources"][relation][key], relation)
			}
		}
		assert.Equal(t, resource["href-vars"], root["resources"][relation]["href-vars"], relation)
		assert.Equal(t, resource["hints"], root["resources"][relation]["hints"], relation)
	}
}

func normalizeRoute(route string) string {
	return strings.TrimSuffix(regexp.MustCompile(`\{[^}]*\}`).ReplaceAllString(route, "{}"), "/")
}
