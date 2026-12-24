package loadbalancer

import (
	"regexp"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

var cipherString = regexp.MustCompile(`^[A-Za-z0-9\-+!:@=_.]+$`)

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/common/validate.py#L473-L581
func checkCiphers(ciphers string) error {
	if ciphers != "" && !cipherString.MatchString(ciphers) {
		return invalid("Invalid characters in cipher string. " +
			"Only alphanumeric, -, +, !, :, @, =, _, and . are allowed.")
	}
	return nil
}

func checkTLSVersions(versions []string) error {
	if versions != nil && len(versions) == 0 {
		return invalid("Empty TLS version list. Either specify at least one TLS " +
			"version or remove this parameter to use the default.")
	}
	if unknown := without(versions, domain.TLSVersions); len(unknown) > 0 {
		return invalid("Invalid TLS versions: %s", strings.Join(unknown, ", "))
	}
	return nil
}

func checkALPNProtocols(protocols []string) error {
	if protocols != nil && len(protocols) == 0 {
		return invalid("Empty ALPN protocol list. Either specify at least one " +
			"ALPN protocol or remove this parameter to use the default.")
	}
	if unknown := without(protocols, domain.ALPNProtocols); len(unknown) > 0 {
		return invalid("Invalid ALPN protocol: %s", strings.Join(unknown, ", "))
	}
	return nil
}

func without(values, known []string) []string {
	unknown := []string{}
	for _, value := range values {
		if !slices.Contains(known, value) {
			unknown = append(unknown, value)
		}
	}
	return unknown
}
