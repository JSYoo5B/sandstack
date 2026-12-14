package compute

import (
	"encoding/json"
	"slices"
)

const (
	trustedCertsField        = "trusted_image_certificates"
	trustedCertsMicroversion = 63
	maxTrustedCerts          = 50
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L528-L537
func parseTrustedCerts(raw json.RawMessage) ([]string, error) {
	invalid := badCreateRequest("Invalid input for field '" + trustedCertsField + "'.")
	if string(raw) == "null" {
		return nil, nil
	}
	var certs []string
	if json.Unmarshal(raw, &certs) != nil || len(certs) < 1 || len(certs) > maxTrustedCerts {
		return nil, invalid
	}
	for i, cert := range certs {
		if cert == "" || slices.Contains(certs[:i], cert) {
			return nil, invalid
		}
	}
	return certs, nil
}
