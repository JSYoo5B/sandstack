package compute

import (
	"bytes"
	"cmp"
	"crypto/sha1"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/platform/sshkey"
)

var (
	ErrKeyPairNotFound    = errors.New("key pair not found")
	ErrKeyPairMarker      = errors.New("key pair marker not found")
	ErrKeyPairExists      = errors.New("key pair already exists")
	ErrKeyPairQuota       = errors.New("Quota exceeded, too many key pairs.")
	ErrInvalidPublicKey   = errors.New("Keypair data is invalid: failed to generate fingerprint")
	ErrKeyPairGeneration  = errors.New("key pair generation failed")
	ErrInvalidCertificate = errors.New("Keypair data is invalid: failed to generate X509 fingerprint")
)

type KeyPairs struct {
	mu     sync.Mutex
	now    func() time.Time
	random io.Reader
	pairs  map[string]map[string]domain.KeyPair
	lastID int
}

func NewKeyPairs(now func() time.Time, random io.Reader) *KeyPairs {
	return &KeyPairs{now: now, random: random, pairs: make(map[string]map[string]domain.KeyPair)}
}

// Import stores a public key when the user has fewer key pairs than quota,
// where a negative quota is unlimited.
func (k *KeyPairs) Import(userID, name, publicKey string, quota int) (domain.KeyPair, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	if !quotaAllows(quota, len(k.pairs[userID])+1) {
		return domain.KeyPair{}, ErrKeyPairQuota
	}
	fingerprint, err := sshkey.Fingerprint(publicKey)
	if err != nil {
		return domain.KeyPair{}, ErrInvalidPublicKey
	}
	return k.save(userID, name, "", publicKey, fingerprint)
}

// ImportX509 stores a PEM certificate as an x509 key pair with Nova's SHA-1
// certificate fingerprint.
func (k *KeyPairs) ImportX509(userID, name, certificate string, quota int) (domain.KeyPair, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	if !quotaAllows(quota, len(k.pairs[userID])+1) {
		return domain.KeyPair{}, ErrKeyPairQuota
	}
	fingerprint, err := x509Fingerprint(certificate)
	if err != nil {
		return domain.KeyPair{}, fmt.Errorf("%w. Error message: %w", ErrInvalidCertificate, err)
	}
	return k.save(userID, name, domain.KeyPairTypeX509, certificate, fingerprint)
}

const (
	pemLoadProblem = "Unable to load PEM file. See https://cryptography.io/en/latest/faq/" +
		"#why-can-t-i-import-my-pem-file for more details."
	missingCertificateProblem = "Valid PEM but no BEGIN CERTIFICATE/END CERTIFICATE delimiters. " +
		"Are you sure this is a certificate?"
	certificateParseProblem = "error parsing asn1 value"
)

// certificateBlock returns the first certificate among the PEM blocks, or the
// text the cryptography library gives Nova when there is none.
func certificateBlock(data []byte) (*pem.Block, string) {
	decoded := false
	for {
		block, rest := pem.Decode(data)
		if block == nil {
			break
		}
		if block.Type == "CERTIFICATE" || block.Type == "X509 CERTIFICATE" {
			return block, ""
		}
		decoded, data = true, rest
	}
	switch {
	case decoded:
		return nil, missingCertificateProblem
	case bytes.Contains(data, []byte("-----BEGIN ")) && bytes.Contains(data, []byte("-----END ")):
		return nil, pemLoadProblem
	}
	return nil, pemLoadProblem + " MalformedFraming"
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/crypto.py#L84-L97
func x509Fingerprint(certificate string) (string, error) {
	block, problem := certificateBlock([]byte(certificate))
	if block == nil {
		return "", errors.New(problem)
	}
	if _, err := x509.ParseCertificate(block.Bytes); err != nil {
		return "", errors.New(certificateParseProblem)
	}
	sum := sha1.Sum(block.Bytes)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = hex.EncodeToString([]byte{b})
	}
	return strings.Join(parts, ":"), nil
}

func (k *KeyPairs) Generate(userID, name string, quota int) (domain.KeyPair, string, error) {
	return k.generate(userID, name, "", quota, func() (privateKey, publicKey, fingerprint string, err error) {
		privateKey, publicKey, err = sshkey.Generate(k.random)
		if err != nil {
			return "", "", "", err
		}
		fingerprint, err = sshkey.Fingerprint(publicKey)
		return privateKey, publicKey, fingerprint, err
	})
}

func (k *KeyPairs) generate(
	userID, name, keyType string, quota int, create func() (privateKey, publicKey, fingerprint string, err error),
) (domain.KeyPair, string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	if !quotaAllows(quota, len(k.pairs[userID])+1) {
		return domain.KeyPair{}, "", ErrKeyPairQuota
	}
	privateKey, publicKey, fingerprint, err := create()
	if err != nil {
		return domain.KeyPair{}, "", errors.Join(ErrKeyPairGeneration, err)
	}
	pair, err := k.save(userID, name, keyType, publicKey, fingerprint)
	if err != nil {
		return domain.KeyPair{}, "", err
	}
	return pair, privateKey, nil
}

func (k *KeyPairs) save(userID, name, keyType, publicKey, fingerprint string) (domain.KeyPair, error) {
	if _, found := k.pairs[userID][name]; found {
		return domain.KeyPair{}, ErrKeyPairExists
	}
	k.lastID++
	pair := domain.KeyPair{
		ID:          k.lastID,
		Name:        name,
		Type:        keyType,
		UserID:      userID,
		PublicKey:   publicKey,
		Fingerprint: fingerprint,
		CreatedAt:   k.now().UTC(),
	}
	if k.pairs[userID] == nil {
		k.pairs[userID] = make(map[string]domain.KeyPair)
	}
	k.pairs[userID][name] = pair
	return pair, nil
}

func (k *KeyPairs) List(userID string) []domain.KeyPair {
	k.mu.Lock()
	defer k.mu.Unlock()

	return slices.SortedFunc(maps.Values(k.pairs[userID]), func(a, b domain.KeyPair) int {
		return cmp.Compare(a.Name, b.Name)
	})
}

// ListPage returns at most limit key pairs ordered by name after the marker.
func (k *KeyPairs) ListPage(userID string, marker *string, limit int) ([]domain.KeyPair, error) {
	pairs := k.List(userID)
	start := 0
	if marker != nil {
		index, found := slices.BinarySearchFunc(pairs, *marker, func(pair domain.KeyPair, name string) int {
			return cmp.Compare(pair.Name, name)
		})
		if !found {
			return nil, ErrKeyPairMarker
		}
		start = index + 1
	}
	pairs = pairs[start:]
	return pairs[:min(limit, len(pairs))], nil
}

func (k *KeyPairs) Get(userID, name string) (domain.KeyPair, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	pair, found := k.pairs[userID][name]
	if !found {
		return domain.KeyPair{}, ErrKeyPairNotFound
	}
	return pair, nil
}

func (k *KeyPairs) Delete(userID, name string) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	if _, found := k.pairs[userID][name]; !found {
		return ErrKeyPairNotFound
	}
	delete(k.pairs[userID], name)
	return nil
}

func (k *KeyPairs) Reset() {
	k.mu.Lock()
	defer k.mu.Unlock()

	k.pairs = make(map[string]map[string]domain.KeyPair)
	k.lastID = 0
}
