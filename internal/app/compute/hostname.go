package compute

import (
	"regexp"
	"strings"
	"unicode"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const maxHostnameLength = 63

var hostnameSeparators = regexp.MustCompile(`[ _.]`)

// Hostname returns the server's stored hostname, or the one Nova derives
// from its name for a server seeded without one.
func Hostname(server domain.Server) string {
	if server.Hostname != "" {
		return server.Hostname
	}
	return defaultHostname(server.Name, server.ID)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/utils.py#L307-L340
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2134-L2143
func defaultHostname(name, serverID string) string {
	var latin strings.Builder
	for _, r := range name {
		if r <= 0xFF {
			latin.WriteRune(r)
		}
	}
	hostname := []rune(latin.String())
	if len(hostname) > maxHostnameLength {
		hostname = hostname[:maxHostnameLength]
	}
	text := hostnameSeparators.ReplaceAllString(string(hostname), "-")
	text = strings.Map(func(r rune) rune {
		if r == '-' || r == '.' || r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) {
			return r
		}
		return -1
	}, text)
	text = strings.Trim(strings.ToLower(text), ".-")
	if text == "" {
		return "Server-" + serverID
	}
	return text
}
