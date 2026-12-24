package keymanager

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/x509/pkix"
	"encoding/asn1"
	"io"
)

const keyDerivationRounds = 2048

type encryptedPrivateKeyInfo struct {
	Algorithm     pkix.AlgorithmIdentifier
	EncryptedData []byte
}

type pbes2Parameters struct{ KeyDerivation, Encryption pkix.AlgorithmIdentifier }

type pbkdf2Parameters struct {
	Salt       []byte
	Iterations int
	PRF        pkix.AlgorithmIdentifier
}

// encryptPKCS8 encrypts a key as BestAvailableEncryption does: PBES2 with
// PBKDF2, HMAC-SHA256 and AES-256-CBC.
// https://github.com/pyca/cryptography/blob/8e03e30e3aae01632a697e903e3593c924f0139d/src/rust/cryptography-key-parsing/src/pkcs8.rs
// https://github.com/pyca/cryptography/blob/8e03e30e3aae01632a697e903e3593c924f0139d/src/rust/cryptography-key-parsing/src/pbe.rs
func encryptPKCS8(random io.Reader, key, passphrase []byte) ([]byte, error) {
	salt, iv := make([]byte, 16), make([]byte, aes.BlockSize)
	if _, err := io.ReadFull(random, salt); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(random, iv); err != nil {
		return nil, err
	}
	derived, err := pbkdf2.Key(sha256.New, string(passphrase), salt, keyDerivationRounds, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(derived)
	if err != nil {
		return nil, err
	}
	padding := aes.BlockSize - len(key)%aes.BlockSize
	encrypted := append(bytes.Clone(key), bytes.Repeat([]byte{byte(padding)}, padding)...)
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(encrypted, encrypted)

	derivation, err := algorithmIdentifier(asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 12}, pbkdf2Parameters{
		Salt: salt, Iterations: keyDerivationRounds,
		PRF: pkix.AlgorithmIdentifier{
			Algorithm: asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 9}, Parameters: asn1.NullRawValue,
		},
	})
	if err != nil {
		return nil, err
	}
	encryption, err := algorithmIdentifier(asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 42}, iv)
	if err != nil {
		return nil, err
	}
	scheme, err := algorithmIdentifier(asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 13},
		pbes2Parameters{KeyDerivation: derivation, Encryption: encryption})
	if err != nil {
		return nil, err
	}
	return asn1.Marshal(encryptedPrivateKeyInfo{Algorithm: scheme, EncryptedData: encrypted})
}

func algorithmIdentifier(oid asn1.ObjectIdentifier, parameters any) (pkix.AlgorithmIdentifier, error) {
	encoded, err := asn1.Marshal(parameters)
	return pkix.AlgorithmIdentifier{Algorithm: oid, Parameters: asn1.RawValue{FullBytes: encoded}}, err
}
