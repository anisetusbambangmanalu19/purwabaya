// Package sessionauth generates and persists purwabaya's RSA keypair,
// the foundation for an upcoming real session-authentication scheme (see
// LoadOrGenerateKeyPair, persist.go, for how cmdServe will obtain one on
// every startup). Fetch the public key with `purwabaya session-pubkey`
// (reads --session-key-path directly, no running serve process needed,
// since the key is a file — see cmd/purwabaya/main.go) or any standard
// tool that reads PEM (e.g. `openssl rsa -in /var/lib/purwabaya/session.pem
// -pubout`).
package sessionauth

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
)

// KeyBits is the RSA key size purwabaya generates. 2048 bits is ample for
// encrypting a short, client-chosen session id (RSA-OAEP/SHA-256 at this
// size can carry up to ~190 bytes of plaintext) while staying fast to
// generate on every serve startup.
const KeyBits = 2048

// KeyPair is purwabaya's RSA keypair — see LoadOrGenerateKeyPair
// (persist.go) for how cmdServe obtains one on every startup.
type KeyPair struct {
	priv *rsa.PrivateKey
}

// GenerateKeyPair generates a fresh KeyPair using crypto/rand. Most
// callers want LoadOrGenerateKeyPair instead, which persists the result;
// this is the one-shot generation half of that.
func GenerateKeyPair() (*KeyPair, error) {
	priv, err := rsa.GenerateKey(rand.Reader, KeyBits)
	if err != nil {
		return nil, fmt.Errorf("sessionauth: generate key: %w", err)
	}
	return &KeyPair{priv: priv}, nil
}

// PublicKeyPEM returns the PKIX/PEM-encoded public key — the exact bytes
// the `purwabaya session-pubkey` CLI subcommand prints, ready to paste
// into a client binary's source for embedding. Since the private key
// this is derived from is now persisted (see LoadOrGenerateKeyPair,
// persist.go), the same public key comes back every time this is called
// against the same key file, across restarts.
func (k *KeyPair) PublicKeyPEM() (string, error) {
	der, err := x509.MarshalPKIXPublicKey(&k.priv.PublicKey)
	if err != nil {
		return "", fmt.Errorf("sessionauth: marshal public key: %w", err)
	}
	block := &pem.Block{Type: "PUBLIC KEY", Bytes: der}
	return string(pem.EncodeToMemory(block)), nil
}
