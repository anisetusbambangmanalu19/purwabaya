# cmd/purwabaya-gui/internal/session

```text
package session // import "equnix.asia/purwabaya/cmd/purwabaya-gui/internal/session"

Package session implements the client side of purwabaya's encrypted-session
bootstrap (internal/sessionauth on the server): pick a session id,
RSA-OAEP/SHA-256-encrypt {"session_id": id} with the server's public key,
base64-encode it. That base64 string is both the POST /session request body's
encrypted_session field and, verbatim, the X-Session-Id header value on every
later request — see internal/sessionauth's package doc comment for why (the
server re-decrypts it each time rather than trusting a plaintext id off the
wire).

FUNCTIONS

func EncryptSessionPayload(pubkeyPEM, sessionID string) (string, error)
    EncryptSessionPayload builds {"session_id": sessionID}, RSA-OAEP/SHA-256
    encrypts it with the PKIX/PEM-encoded public key in pubkeyPEM (the exact
    text `purwabaya session-pubkey` prints, or any standard PEM public key),
    and returns the base64-encoded ciphertext — ready to use as both
    encrypted_session and, afterward, X-Session-Id.

```
