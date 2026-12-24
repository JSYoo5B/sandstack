package loadbalancer

import (
	"encoding/hex"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// Certificates reads what TLS references name in the Key Manager. Octavia first
// adds its own user to the access list of a secret or container with the token
// of the caller. Both methods therefore report false unless the caller may
// change that list, and for anything that does not exist.
type Certificates interface {
	// Secret returns a payload, which is empty when none was stored.
	Secret(caller Credentials, id string) (payload []byte, found bool)
	CertificateContainer(caller Credentials, id string) (CertificateContainer, bool)
}

// CertificateContainer names the secrets of a container of the certificate
// type. An ID is empty when the container lacks the secret.
type CertificateContainer struct {
	Certificate   string
	PrivateKey    string
	Passphrase    string
	Intermediates string
}

// parseReference finds the ID as Barbican's client does. It ignores the host,
// and the path only has to tell a secret from a container.
// https://github.com/openstack/python-barbicanclient/blob/7.0.0/barbicanclient/v1/acls.py
// https://github.com/openstack/python-barbicanclient/blob/7.0.0/barbicanclient/base.py
func parseReference(reference string) (id string, secret, ok bool) {
	reference = strings.TrimRight(reference, "/")
	secret = strings.Contains(reference, "/secrets")
	if !secret && !strings.Contains(reference, "/containers") {
		return "", false, false
	}
	digits := strings.ToLower(strings.ReplaceAll(reference[strings.LastIndexByte(reference, '/')+1:], "-", ""))
	if decoded, err := hex.DecodeString(digits); err != nil || len(decoded) != 16 {
		return "", false, false
	}
	return strings.Join(
		[]string{digits[:8], digits[8:12], digits[12:16], digits[16:20], digits[20:]}, "-"), secret, true
}

// maxDerivationRounds keeps the encrypted private keys of one request from
// occupying the service for long.
const maxDerivationRounds = 4_000_000

// tlsCheck checks the TLS references of one request. It reads each server
// certificate once, however many listeners and pools name it.
type tlsCheck struct {
	certificates Certificates
	caller       Credentials
	checked      map[string]checkedCertificate
	// rounds is the work that is left for deriving keys from passphrases.
	rounds int
}

type checkedCertificate struct{ named, usable bool }

func (s *Service) newTLSCheck(caller Credentials) *tlsCheck {
	return &tlsCheck{
		certificates: s.certificates, caller: caller,
		checked: make(map[string]checkedCertificate), rounds: maxDerivationRounds,
	}
}

func badReferences(references []string) error {
	listed := []any{}
	for _, reference := range references {
		listed = append(listed, reference)
	}
	return refuse(KindInvalid, "Could not retrieve certificate: %s", pythontext.ValueRepr(listed))
}

// serverCertificates refuses the server certificates that Octavia cannot use.
// Without a Key Manager nothing is checked.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/base.py#L249-L262
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/common/tls_utils/cert_parser.py
func (c *tlsCheck) serverCertificates(defaultRef string, sniRefs []string) error {
	if c.certificates == nil {
		return nil
	}
	bad, nameless := []string{}, make(map[string]bool)
	references := append([]string{}, sniRefs...)
	if defaultRef != "" {
		references = append(references, defaultRef)
	}
	for _, reference := range references {
		certificate := c.serverCertificate(reference)
		if !certificate.usable {
			bad = append(bad, reference)
		} else if !certificate.named {
			nameless[reference] = true
		}
	}
	if len(bad) > 0 {
		return badReferences(bad)
	}
	if nameless[defaultRef] {
		return refuse(KindInvalid, "No CN or DNSName(s) found in certificate. The certificate is invalid.")
	}
	for _, reference := range sniRefs {
		if nameless[reference] {
			return refuse(KindInvalid, "Could not retrieve certificate: %s", reference)
		}
	}
	return nil
}

// serverCertificate reports whether a certificate is usable and names a host. A
// secret must hold a PKCS12 bundle, which is not read here.
func (c *tlsCheck) serverCertificate(reference string) checkedCertificate {
	id, secret, ok := parseReference(reference)
	if !ok {
		return checkedCertificate{}
	}
	if secret {
		_, found := c.certificates.Secret(c.caller, id)
		return checkedCertificate{named: true, usable: found}
	}
	certificate, known := c.checked[id]
	if !known {
		certificate.named, certificate.usable = c.container(id)
		c.checked[id] = certificate
	}
	return certificate
}

func (c *tlsCheck) container(id string) (named, usable bool) {
	container, found := c.certificates.CertificateContainer(c.caller, id)
	if !found {
		return false, false
	}
	var certificate, key, passphrase, intermediates []byte
	for _, part := range []struct {
		id       string
		required bool
		payload  *[]byte
	}{
		{container.Certificate, true, &certificate},
		{container.PrivateKey, true, &key},
		{container.Passphrase, false, &passphrase},
		{container.Intermediates, false, &intermediates},
	} {
		if part.id == "" && !part.required {
			continue
		}
		payload, found := c.certificates.Secret(c.caller, part.id)
		if !found || len(payload) == 0 {
			return false, false
		}
		*part.payload = payload
	}
	parsed, err := parseCertificate(certificate)
	if err != nil || !readableIntermediates(intermediates) || !keyMatches(parsed, key, passphrase, &c.rounds) {
		return false, false
	}
	return parsed.Subject.CommonName != "" || len(parsed.DNSNames) > 0, true
}

// clientCA refuses an unusable client CA certificate and a revocation list
// that the CA did not sign.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/base.py#L264-L320
func (c *tlsCheck) clientCA(caRef, crlRef string) error {
	if c.certificates == nil || caRef == "" {
		return nil
	}
	bad := []string{}
	read := func(reference string) []byte {
		if id, secret, ok := parseReference(reference); ok && secret {
			if payload, found := c.certificates.Secret(c.caller, id); found {
				return payload
			}
		}
		bad = append(bad, reference)
		return nil
	}
	authority := read(caRef)
	var revocations []byte
	if crlRef != "" {
		revocations = read(crlRef)
	}
	if len(bad) > 0 {
		return badReferences(bad)
	}
	parsed, err := parseCertificate(authority)
	if err != nil {
		return invalid("The client authentication CA certificate is invalid. "+
			"It must be a valid x509 PEM format certificate. Error: %s", err)
	}
	if len(revocations) == 0 {
		return nil
	}
	signed, err := signedRevocationList(parsed, revocations)
	if err != nil {
		return invalid("The client authentication certificate revocation list is invalid. "+
			"It must be a valid x509 PEM format certificate revocation list. Error: %s", err)
	}
	if !signed {
		return invalid("The CRL specified is not valid for client certificate authority reference supplied.")
	}
	return nil
}

func (c *tlsCheck) listenerUpdate(listener *domain.Listener, update ListenerUpdate) error {
	defaultRef, sniRefs := "", []string{}
	set(&defaultRef, update.DefaultTLSContainerRef)
	set(&sniRefs, update.SNIContainerRefs)
	if err := c.serverCertificates(defaultRef, sniRefs); err != nil {
		return err
	}
	// Octavia still checks a stored reference that the request clears.
	caRef, crlRef := listener.ClientCAContainerRef, listener.ClientCRLContainerRef
	if given(update.ClientCAContainerRef) {
		caRef = *update.ClientCAContainerRef
	}
	if given(update.ClientCRLContainerRef) {
		crlRef = *update.ClientCRLContainerRef
	}
	return c.clientCA(caRef, crlRef)
}

func (c *tlsCheck) poolUpdate(pool *domain.Pool, update PoolUpdate) error {
	certificateRef, caRef, crlRef := "", pool.CAContainerRef, pool.CRLContainerRef
	set(&certificateRef, update.TLSContainerRef)
	set(&caRef, update.CAContainerRef)
	set(&crlRef, update.CRLContainerRef)
	if err := c.serverCertificates(certificateRef, nil); err != nil {
		return err
	}
	return c.clientCA(caRef, crlRef)
}
