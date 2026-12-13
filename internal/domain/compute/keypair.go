package compute

import "time"

const (
	KeyPairTypeSSH  = "ssh"
	KeyPairTypeX509 = "x509"
)

type KeyPair struct {
	ID   int
	Name string
	// Type is KeyPairTypeX509 for a certificate; an empty Type is an SSH key.
	Type        string
	UserID      string
	PublicKey   string
	Fingerprint string
	CreatedAt   time.Time
}
