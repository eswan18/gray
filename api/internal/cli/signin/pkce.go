package signin

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
)

// randomBytes is how much randomness goes into a PKCE verifier and into a
// sign-in's state: 256 bits each.
const randomBytes = 32

// NewPKCE returns a PKCE verifier and its S256 challenge (RFC 7636): the
// verifier is 32 bytes from random in unpadded base64url, 43 characters, and
// the challenge the unpadded base64url SHA-256 of the verifier. A nil random
// is crypto/rand. The verifier never leaves the process except in the code
// exchange's body.
func NewPKCE(random io.Reader) (verifier, challenge string, err error) {
	verifier, err = randomString(random)
	if err != nil {
		return "", "", fmt.Errorf("making the PKCE verifier: %w", err)
	}
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

// randomString is randomBytes from random (nil: crypto/rand) in unpadded
// base64url. Too few bytes is an error, never a shorter string.
func randomString(random io.Reader) (string, error) {
	if random == nil {
		random = rand.Reader
	}
	b := make([]byte, randomBytes)
	if _, err := io.ReadFull(random, b); err != nil {
		return "", fmt.Errorf("reading random bytes: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
