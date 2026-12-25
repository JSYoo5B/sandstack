package webob

import (
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQueryParametersReadEveryPairAsWebObDoes(t *testing.T) {
	for raw, expected := range map[string][]QueryParameter{
		"":                    nil,
		"&;&":                 nil,
		"b=2&a=1&b=1":         {{"b", "2"}, {"a", "1"}, {"b", "1"}},
		"name=%my%name%":      {{"name", "%my%name%"}},
		"name=%41%zz":         {{"name", "A%zz"}},
		"name=a;b=c;;d":       {{"name", "a"}, {"b", "c"}, {"d", ""}},
		"name=a%3Bb%26c%3Dd":  {{"name", "a;b&c=d"}},
		"n+m=a+b%2Bc":         {{"n m", "a b+c"}},
		"=v&name&k=a=b":       {{"", "v"}, {"name", ""}, {"k", "a=b"}},
		"k%C3%A9y=%E2%82%AC":  {{"kéy", "€"}},
		"a=%2&b=%+2&c=%2+d":   {{"a", "\x02"}, {"b", "\x02"}, {"c", "\x02d"}},
		"a=%-0&b=%-1&c=%_1":   {{"a", "\x00"}, {"b", "%-1"}, {"c", "%_1"}},
		"a=%&b=%%41&c=%+&d=x": {{"a", "%"}, {"b", "%A"}, {"c", "% "}, {"d", "x"}},
		"a=%88":               {{"a", "\x88"}},
	} {
		assert.Equal(t, expected, QueryParameters(raw), raw)
	}
}

func TestWellFormedQueriesReadAsNetURLReadsThem(t *testing.T) {
	for _, raw := range []string{
		"", "a=1&b=2&a=3", "a", "a=", "=a", "&&a=1&", "a=b=c", "a+b=c+d&%26=%3D", "k%C3%A9y=%00%ff",
	} {
		expected, err := url.ParseQuery(raw)
		require.NoError(t, err)

		values, err := ParseQuery(raw)

		require.NoError(t, err)
		assert.Equal(t, expected, values, raw)
	}
}

func TestParseQueryKeepsTheParameterLimitOfNetURL(t *testing.T) {
	within := strings.Repeat("a=1&", 9_999)

	values, err := ParseQuery(within)
	_, exceeded := ParseQuery(within + "&a=1")

	require.NoError(t, err)
	assert.Len(t, values["a"], 9_999)
	assert.Error(t, exceeded)
	assert.Len(t, Query(within + "&a=1")["a"], 10_000)
}

func TestQueryNamesKeepFirstPositions(t *testing.T) {
	assert.Equal(t, []string{"b", "%zz", ""}, QueryNames("b=1&%zz=2;b=3&=4&"))
}

func TestIsUTF8QueryChecksNamesAndValues(t *testing.T) {
	assert.True(t, IsUTF8Query("k%C3%A9y=%zz;x"))
	assert.False(t, IsUTF8Query("a=1&%88=x"))
	assert.Equal(t, "\x88", UndecodableText("a=1&b=%88"))
}
