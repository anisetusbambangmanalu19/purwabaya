// Package session implements the client side of purwabaya's
// encrypted-session bootstrap (internal/sessionauth on the server): pick
// a session id, RSA-OAEP/SHA-256-encrypt {"session_id": id} with the
// server's public key, base64-encode it. That base64 string is both the
// POST /session request body's encrypted_session field and, verbatim,
// the X-Session-Id header value on every later request — see
// internal/sessionauth's package doc comment for why (the server
// re-decrypts it each time rather than trusting a plaintext id off the
// wire).
package session

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
)

// EncryptSessionPayload builds {"session_id": sessionID}, RSA-OAEP/SHA-256
// encrypts it with the PKIX/PEM-encoded public key in pubkeyPEM (the
// exact text `purwabaya session-pubkey` prints, or any standard PEM
// public key), and returns the base64-encoded ciphertext — ready to use
// as both encrypted_session and, afterward, X-Session-Id.
func EncryptSessionPayload(pubkeyPEM, sessionID string) (string, error) {
	pub, err := parsePublicKey(pubkeyPEM)
	if err != nil {
		return "", err
	}

	plaintext, err := json.Marshal(struct {
		SessionID string `json:"session_id"`
	}{sessionID})
	if err != nil {
		return "", fmt.Errorf("session: encode payload: %w", err)
	}

	ciphertext, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, pub, plaintext, nil)
	if err != nil {
		return "", fmt.Errorf("session: encrypt: %w", err)
	}
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

// parsePublicKey decodes a PEM block containing a PKIX-encoded RSA
// public key (what x509.MarshalPKIXPublicKey / `openssl rsa -pubout`
// produce — matches internal/sessionauth.KeyPair.PublicKeyPEM exactly).
func parsePublicKey(pemText string) (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		return nil, fmt.Errorf("session: no PEM block found in public key")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("session: parse public key: %w", err)
	}
	rsaKey, ok := key.(*rsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("session: public key is not RSA (got %T)", key)
	}
	return rsaKey, nil
}
