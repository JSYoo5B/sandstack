package identity

import (
	"testing"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/stretchr/testify/assert"
)

func TestDomainConfigInterpolationTestsEmptinessWithoutExposingSensitiveValues(t *testing.T) {
	sensitive := map[string]any{
		"password": "", "nonempty": "secret", "null": nil, "zero": 0,
		"false": false, "list": []any{}, "object": map[string]any{}, "": "", "nested(key)": "",
	}
	for _, format := range []string{
		"", "%(password)s", "%(password).s", "%(password)00s", "%(password)+#- s",
		"%(password)hs", "%(password)ls", "%(password)Ls", "%(password).2147483647s",
		"%(nonempty).0s", "%(nonempty).0r", "%(nonempty).0a", "%(null).0s",
		"%(false).0r", "%(list).0a", "%()s", "%(nested(key))s",
		"%.0s", "%.0r", "%.0a", "%.s", "%#.0s", "%-0.0r",
		"%.0s%(password)s", "%(password)s%(nonempty).0s", "%(password)s%(password)s",
	} {
		assert.False(t, domainConfigFormattedStringTruthy(format, sensitive), format)
	}
	for _, format := range []string{
		"literal", "prefix%(password)s", "%(password)s suffix", "%%", "%(password)s%%",
		"%(nonempty)s", "%(null)s", "%(zero)s", "%(false)s", "%(list)s", "%(object)s",
		"%(password)r", "%(password)a", "%(nonempty).1s", "%(password)1s", "%(password)-1.0s",
		"%s", "%r", "%a", "%(missing).0s", "%(password", "%", "%.", "%(password)lls",
		"%(password)*s", "%(password).*s", "%*.0s", "%.*s", "%.2147483648s",
		"%(password).2147483648s", "%(password)s%.0s", "%.0s%.0s", "%(password).0q",
		"%(password).0d", "%(zero).0d", "%(password).0c", "%(password).0%",
	} {
		assert.True(t, domainConfigFormattedStringTruthy(format, sensitive), format)
	}
}

func TestDomainConfigOptionInterpolationKeepsStoredAndSensitiveValuesUntouched(t *testing.T) {
	config := domain.DomainConfig{
		"identity": map[string]any{"driver": "%(password)s"},
		"ldap": map[string]any{
			"password": "", "url": "%(password)s", "user": "%.0s", "suffix": "%(missing)s",
		},
	}
	assert.False(t, domainConfigOptionTruthy(config, "identity", "driver"))
	assert.False(t, domainConfigOptionTruthy(config, "ldap", "url"))
	assert.False(t, domainConfigOptionTruthy(config, "ldap", "user"))
	assert.True(t, domainConfigOptionTruthy(config, "ldap", "suffix"))
	assert.Equal(t, "%(password)s", config["ldap"].(map[string]any)["url"])
	config["ldap"].(map[string]any)["password"] = "%.0s"
	assert.True(t, domainConfigOptionTruthy(config, "ldap", "password"), "sensitive options are not interpolated")
	assert.True(t, domainConfigOptionTruthy(config, "ldap", "url"))
}
