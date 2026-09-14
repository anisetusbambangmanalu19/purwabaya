package sessionauth

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
)

// DefaultKeyPath is the default location for the persisted RSA keypair
// (see LoadOrGenerateKeyPair).
const DefaultKeyPath = "/var/lib/purwabaya/session.pem"

// SaveKeyPair writes k's private key to path as a PEM-encoded PKCS#1
// "RSA PRIVATE KEY" block (creating the parent directory if needed),
// with owner-only permissions (0600) since this is private key material.
// The public key isn't written separately — it's fully derivable from
// the private key, including with standard tooling (e.g. `openssl rsa
// -in path -pubout`), so there's nothing extra to keep in sync.
func SaveKeyPair(path string, k *KeyPair) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("sessionauth: create directory for %s: %w", path, err)
	}
	der := x509.MarshalPKCS1PrivateKey(k.priv)
	block := &pem.Block{Type: "RSA PRIVATE KEY", Bytes: der}
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0600); err != nil {
		return fmt.Errorf("sessionauth: write %s: %w", path, err)
	}
	return nil
}

// LoadKeyPair reads a PEM-encoded PKCS#1 RSA private key from path, as
// written by SaveKeyPair.
func LoadKeyPair(path string) (*KeyPair, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("sessionauth: read %s: %w", path, err)
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, fmt.Errorf("sessionauth: %s: no PEM block found", path)
	}
	priv, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("sessionauth: parse private key in %s: %w", path, err)
	}
	return &KeyPair{priv: priv}, nil
}

// LoadOrGenerateKeyPair loads the keypair at path if it already exists,
// otherwise generates a fresh one and saves it there. This is what
// cmdServe calls on every startup — so, unlike this package's earlier
// in-memory-only behavior, a restart reuses the same key instead of
// invalidating every previously-created session and any externally-held
// copy of the public key. Deleting the file forces a new keypair to be
// generated (and a new file written) on the next startup.
func LoadOrGenerateKeyPair(path string) (*KeyPair, error) {
	if _, err := os.Stat(path); err == nil {
		return LoadKeyPair(path)
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("sessionauth: stat %s: %w", path, err)
	}
	k, err := GenerateKeyPair()
	if err != nil {
		return nil, err
	}
	if err := SaveKeyPair(path, k); err != nil {
		return nil, err
	}
	return k, nil
}
