package baremetal

import (
	"regexp"
	"strings"
	"sync"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
)

const maskedSecret = "******"

// sanitizedKeys mark a value as secret when a key contains one of them.
//
// https://github.com/openstack/oslo.utils/blob/2c0aee65e966303b6f9f350687bf70a0d2f8f77b/oslo_utils/strutils.py
var sanitizedKeys = []string{
	"adminpass", "admin_pass", "password", "admin_password", "auth_token", "new_pass",
	"auth_password", "secret_uuid", "secret", "sys_pswd", "token", "configdrive",
	"chappassword", "encrypted_key", "private_key", "fernetkey", "sslkey", "passphrase",
	"cephclusterfsid", "octaviaheartbeatkey", "rabbitcookie", "cephmanilaclientkey",
	"pacemakerremoteauthkey", "designaterndckey", "cephadminkey", "heatauthencryptionkey",
	"cephclientkey", "keystonecredential", "barbicansimplecryptokek", "cephrgwkey",
	"swifthashsuffix", "migrationsshkey", "cephmdskey", "cephmonkey", "chapsecret",
}

type maskPattern struct {
	expression  *regexp.Regexp
	replacement string
}

// maskPatterns are those of mask_password, which find secrets inside a string.
var maskPatterns = sync.OnceValue(func() map[string][]maskPattern {
	templates := []struct{ expression, replacement string }{
		{`(KEY[0-9]*\s*[=]\s*["'])[^"']*(["'])`, "${1}SECRET${2}"},
		{`(KEY[0-9]*\s*[=]\s*["])[^"]*(["])`, "${1}SECRET${2}"},
		{`(KEY[0-9]*\s*[=]\s*['])[^']*(['])`, "${1}SECRET${2}"},
		{`(KEY[0-9]*\s+["'])[^"']*(["'])`, "${1}SECRET${2}"},
		{`([-]{2}KEY[0-9]*\s+)[^'^"^=^\s]+([\s]*)`, "${1}SECRET${2}"},
		{`(<KEY[0-9]*>)[^<]*(</KEY[0-9]*>)`, "${1}SECRET${2}"},
		{`(["']KEY[0-9]*["']\s*:\s*["'])[^"']*(["'])`, "${1}SECRET${2}"},
		{`(['"][^"']*KEY[0-9]*['"]\s*:\s*u?['"])[^"']*(['"])`, "${1}SECRET${2}"},
		{`(['"][^'"]*KEY[0-9]*['"]\s*,\s*'--?[A-z]+'\s*,\s*u?['"])[^"']*(['"])`, "${1}SECRET${2}"},
		{`(KEY[0-9]*\s*--?[A-z]+\s*)\S+(\s*)`, "${1}SECRET${2}"},
		{`(KEY[0-9]*\s*[=]\s*)[^\s^'^"]+`, "${1}SECRET"},
		{`(['"][^"']*KEY[0-9]*['"]\s*:\s*u?['"].*['"])[^"']*(['"])`, "${1}"},
	}
	patterns := make(map[string][]maskPattern, len(sanitizedKeys))
	for _, key := range sanitizedKeys {
		for _, template := range templates {
			patterns[key] = append(patterns[key], maskPattern{
				expression:  regexp.MustCompile(`(?is)` + strings.ReplaceAll(template.expression, "KEY", key)),
				replacement: strings.ReplaceAll(template.replacement, "SECRET", maskedSecret),
			})
		}
	}
	return patterns
})

func isSecretKey(key string) bool {
	lowered := strings.ToLower(key)
	for _, marker := range sanitizedKeys {
		if strings.Contains(lowered, marker) {
			return true
		}
	}
	return false
}

func maskText(value string) string {
	lowered := strings.ToLower(value)
	for _, key := range sanitizedKeys {
		if !strings.Contains(lowered, key) {
			continue
		}
		for _, pattern := range maskPatterns()[key] {
			value = pattern.expression.ReplaceAllString(value, pattern.replacement)
		}
	}
	return value
}

func maskValue(value any) any {
	switch value := value.(type) {
	case string:
		return maskText(value)
	case map[string]any:
		return maskDocument(value)
	case []any:
		masked := make([]any, len(value))
		for i, item := range value {
			masked[i] = maskValue(item)
		}
		return masked
	default:
		return value
	}
}

// maskDocument is mask_dict_password: a nested object keeps its shape even
// under a secret key.
func maskDocument(document map[string]any) map[string]any {
	masked := make(map[string]any, len(document))
	for key, value := range document {
		if _, nested := value.(map[string]any); !nested && isSecretKey(key) {
			masked[key] = maskedSecret
			continue
		}
		masked[key] = maskValue(value)
	}
	return masked
}

func maskKeys(document map[string]any, keys ...string) {
	for _, key := range keys {
		switch document[key] {
		case nil, "", false:
		default:
			document[key] = maskedSecret
		}
	}
}

func redaction(message string) map[string]any { return map[string]any{"content": message} }

// sanitize hides what the caller may not read, on a copy of the node.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/node.py
func (s *Service) sanitize(caller Caller, stored *domain.Node) domain.Node {
	node := stored.Clone()
	node.DriverInfo = maskDocument(node.DriverInfo)
	maskKeys(node.DriverInfo, "snmp_auth_key", "snmp_priv_key")
	node.InstanceInfo = maskDocument(node.InstanceInfo)
	maskKeys(node.InstanceInfo, "configdrive", "image_url")
	node.Internal = maskDocument(node.Internal)
	for _, step := range []*map[string]any{&node.CleanStep, &node.DeployStep, &node.ServiceStep} {
		*step = maskDocument(*step)
	}

	target := ownership(node.Owner, node.Lessee)
	if s.allows(caller, "node:get:filter_threshold", target) {
		return node
	}
	if !s.allows(caller, "node:get:last_error", target) {
		node.LastError = "** Value Redacted - Requires baremetal:node:get:last_error permission. **"
	}
	if !s.allows(caller, "node:get:reservation", target) {
		node.Reservation = "** Redacted - requires baremetal:node:get:reservation permission. **"
	}
	if !s.allows(caller, "node:get:driver_internal_info", target) {
		node.Internal = redaction("** Redacted - Requires baremetal:node:get:driver_internal_info permission. **")
	}
	if !s.allows(caller, "node:get:driver_info", target) {
		node.DriverInfo = redaction("** Redacted - requires baremetal:node:get:driver_info permission. **")
	}
	return node
}
