package server_test

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/crypto.py#L84-L97
func TestNovaX509KeyPairFingerprintErrors(t *testing.T) {
	call := hostAdminCall(t)
	const (
		prefix = "Keypair data is invalid: failed to generate X509 fingerprint. Error message: "
		load   = "Unable to load PEM file. See https://cryptography.io/en/latest/faq/" +
			"#why-can-t-i-import-my-pem-file for more details."
	)
	tests := []struct{ name, certificate, detail string }{
		{"no PEM block", "ssh-rsa AAAA", load + " MalformedFraming"},
		{"unreadable PEM block", "-----BEGIN CERTIFICATE-----\n!!!!\n-----END CERTIFICATE-----\n", load},
		{"another label", "-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n",
			"Valid PEM but no BEGIN CERTIFICATE/END CERTIFICATE delimiters. Are you sure this is a certificate?"},
		{"not a certificate", "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n",
			"error parsing asn1 value"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			status, body := call(http.MethodPost, "/os-keypairs", "2.2",
				`{"keypair":{"name":"cert","type":"x509","public_key":`+strconv.Quote(test.certificate)+`}}`)

			assert.Equal(t, http.StatusBadRequest, status)
			assert.JSONEq(t,
				`{"badRequest":{"code":400,"message":`+strconv.Quote(prefix+test.detail)+`}}`, string(body))
		})
	}
}
