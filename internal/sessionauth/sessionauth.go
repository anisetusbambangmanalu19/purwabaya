// Package sessionauth turns X-Session-Id from presence-only audit
// metadata into an actual authentication mechanism, on by default on
// serve — set $PURWABAYA_SESSION_AUTH to 0/false/off/no to disable (see
// cmd/purwabaya/main.go). purwabaya
// loads its RSA keypair from disk on every serve startup, generating and
// saving a fresh one the first time (see LoadOrGenerateKeyPair) — so
// unlike an in-memory-only key, a restart keeps every previously-created
// session and any externally-held copy of the public key valid. There is
// deliberately no HTTP endpoint serving the public key — fetch it with
// `purwabaya session-pubkey` (reads --session-key-path directly — no
// running serve process needed, since the key is a file now, see
// cmd/purwabaya/main.go) or any standard tool that reads PEM (e.g.
// `openssl rsa -in /var/lib/purwabaya/session.pem -pubout`). A client
// embeds that public key in its own binary, encrypts a session id of its
// own choosing with
// it, and POSTs the ciphertext to /session; purwabaya decrypts with the
// matching private key and remembers the plaintext session id as valid
// for DefaultTimeout, sliding — every subsequent request that presents
// the same id (now in plaintext, via the ordinary X-Session-Id header)
// extends its validity, so an actively-used session never expires on its
// own, only one that's gone idle does. Multiple sessions can be valid at
// once (e.g. several Caraka Cloud callers or replicas), not just a
// single global one.
package sessionauth

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"sync"
	"time"
)

// KeyBits is the RSA key size purwabaya generates. 2048 bits is ample for
// encrypting a short, client-chosen session id (RSA-OAEP/SHA-256 at this
// size can carry up to ~190 bytes of plaintext) while staying fast to
// generate on every serve startup.
const KeyBits = 2048

// DefaultTimeout is how long an idle session stays valid — a sliding
// window refreshed by Store.Touch on every request that presents it, not
// a fixed TTL counted from when the session was created.
const DefaultTimeout = 3 * time.Minute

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

// Decrypt recovers the plaintext session id from an RSA-OAEP(SHA-256)
// ciphertext produced by a client encrypting with this KeyPair's public
// key (obtained by whatever means — see the package doc comment).
func (k *KeyPair) Decrypt(ciphertext []byte) ([]byte, error) {
	pt, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, k.priv, ciphertext, nil)
	if err != nil {
		return nil, fmt.Errorf("sessionauth: decrypt: %w", err)
	}
	return pt, nil
}

// Store tracks currently-valid session ids with a sliding idle timeout.
// Safe for concurrent use.
type Store struct {
	mu      sync.Mutex
	timeout time.Duration
	expiry  map[string]time.Time
}

// NewStore builds an empty Store with the given idle timeout.
func NewStore(timeout time.Duration) *Store {
	return &Store{timeout: timeout, expiry: make(map[string]time.Time)}
}

// Add registers session as valid, starting its idle timer now. Called
// once, right after POST /session successfully decrypts a session id —
// overwrites any existing entry for the same id, restarting its timer.
func (s *Store) Add(session string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expiry[session] = time.Now().Add(s.timeout)
}

// Touch reports whether session is currently valid and, if so, extends
// its idle timer by another timeout from now (sliding expiry). An
// already-expired entry is evicted here rather than left for a
// background sweep — lazy, on-access cleanup is the only kind this store
// does.
func (s *Store) Touch(session string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.expiry[session]
	if !ok {
		return false
	}
	if time.Now().After(exp) {
		delete(s.expiry, session)
		return false
	}
	s.expiry[session] = time.Now().Add(s.timeout)
	return true
}
