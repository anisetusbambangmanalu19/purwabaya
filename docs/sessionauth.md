# equnix.asia/purwabaya/internal/sessionauth

```text
package sessionauth // import "equnix.asia/purwabaya/internal/sessionauth"

Package sessionauth turns X-Session-Id from presence-only audit
metadata into an actual authentication mechanism, on by default on
serve — set $PURWABAYA_SESSION_AUTH to 0/false/off/no to disable (see
cmd/purwabaya/main.go). purwabaya loads its RSA keypair from disk on
every serve startup, generating and saving a fresh one the first time
(see LoadOrGenerateKeyPair) — so unlike an in-memory-only key, a restart
keeps every previously-created session and any externally-held copy of the
public key valid. There is deliberately no HTTP endpoint serving the public
key — fetch it with `purwabaya session-pubkey` (reads --session-key-path
directly — no running serve process needed, since the key is a file now,
see cmd/purwabaya/main.go) or any standard tool that reads PEM (e.g. `openssl
rsa -in /var/lib/purwabaya/session.pem -pubout`). A client embeds that public
key in its own binary, encrypts a session id of its own choosing with it,
and POSTs the ciphertext to /session; purwabaya decrypts with the matching
private key and remembers the plaintext session id as valid for DefaultTimeout,
sliding — every subsequent request that presents the same id (now in plaintext,
via the ordinary X-Session-Id header) extends its validity, so an actively-used
session never expires on its own, only one that's gone idle does. Multiple
sessions can be valid at once (e.g. several Caraka Cloud callers or replicas),
not just a single global one.

CONSTANTS

const DefaultKeyPath = "/var/lib/purwabaya/session.pem"
    DefaultKeyPath is the default location for the persisted RSA keypair (see
    LoadOrGenerateKeyPair).

const DefaultTimeout = 3 * time.Minute
    DefaultTimeout is how long an idle session stays valid — a sliding window
    refreshed by Store.Touch on every request that presents it, not a fixed TTL
    counted from when the session was created.

const KeyBits = 2048
    KeyBits is the RSA key size purwabaya generates. 2048 bits is ample for
    encrypting a short, client-chosen session id (RSA-OAEP/SHA-256 at this size
    can carry up to ~190 bytes of plaintext) while staying fast to generate on
    every serve startup.


FUNCTIONS

func SaveKeyPair(path string, k *KeyPair) error
    SaveKeyPair writes k's private key to path as a PEM-encoded PKCS#1
    "RSA PRIVATE KEY" block (creating the parent directory if needed), with
    owner-only permissions (0600) since this is private key material. The public
    key isn't written separately — it's fully derivable from the private key,
    including with standard tooling (e.g. `openssl rsa -in path -pubout`),
    so there's nothing extra to keep in sync.


TYPES

type KeyPair struct {
	// Has unexported fields.
}
    KeyPair is purwabaya's RSA keypair — see LoadOrGenerateKeyPair (persist.go)
    for how cmdServe obtains one on every startup.

func GenerateKeyPair() (*KeyPair, error)
    GenerateKeyPair generates a fresh KeyPair using crypto/rand. Most callers
    want LoadOrGenerateKeyPair instead, which persists the result; this is the
    one-shot generation half of that.

func LoadKeyPair(path string) (*KeyPair, error)
    LoadKeyPair reads a PEM-encoded PKCS#1 RSA private key from path, as written
    by SaveKeyPair.

func LoadOrGenerateKeyPair(path string) (*KeyPair, error)
    LoadOrGenerateKeyPair loads the keypair at path if it already exists,
    otherwise generates a fresh one and saves it there. This is what cmdServe
    calls on every startup — so, unlike this package's earlier in-memory-only
    behavior, a restart reuses the same key instead of invalidating every
    previously-created session and any externally-held copy of the public key.
    Deleting the file forces a new keypair to be generated (and a new file
    written) on the next startup.

func (k *KeyPair) Decrypt(ciphertext []byte) ([]byte, error)
    Decrypt recovers the plaintext session id from an RSA-OAEP(SHA-256)
    ciphertext produced by a client encrypting with this KeyPair's public key
    (obtained by whatever means — see the package doc comment).

func (k *KeyPair) PublicKeyPEM() (string, error)
    PublicKeyPEM returns the PKIX/PEM-encoded public key — the exact bytes the
    `purwabaya session-pubkey` CLI subcommand prints, ready to paste into a
    client binary's source for embedding. Since the private key this is derived
    from is now persisted (see LoadOrGenerateKeyPair, persist.go), the same
    public key comes back every time this is called against the same key file,
    across restarts.

type Store struct {
	// Has unexported fields.
}
    Store tracks currently-valid session ids with a sliding idle timeout.
    Safe for concurrent use.

func NewStore(timeout time.Duration) *Store
    NewStore builds an empty Store with the given idle timeout.

func (s *Store) Add(session string)
    Add registers session as valid, starting its idle timer now. Called once,
    right after POST /session successfully decrypts a session id — overwrites
    any existing entry for the same id, restarting its timer.

func (s *Store) Touch(session string) bool
    Touch reports whether session is currently valid and, if so, extends its
    idle timer by another timeout from now (sliding expiry). An already-expired
    entry is evicted here rather than left for a background sweep — lazy,
    on-access cleanup is the only kind this store does.

```
