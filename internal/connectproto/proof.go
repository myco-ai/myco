// Package connectproto defines replay-protected host possession proofs. No account
// credential or tunnel token is part of a proof, URL, or logged command argument.
package connectproto

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const OwnerHeader = "X-Myco-Connect-Owner"
const TimeHeader = "X-Myco-Connect-Time"
const NonceHeader = "X-Myco-Connect-Nonce"
const SignatureHeader = "X-Myco-Connect-Signature"

func HostID(pub ed25519.PublicKey) string {
	h := sha256.Sum256(pub)
	return "cnh_" + hex.EncodeToString(h[:16])
}
func message(method, path, owner, stamp, nonce string, body []byte) []byte {
	h := sha256.Sum256(body)
	return []byte(strings.Join([]string{"myco-connect-v1", method, path, owner, stamp, nonce, hex.EncodeToString(h[:])}, "\n"))
}
func Sign(r *http.Request, body []byte, key ed25519.PrivateKey, owner string, now time.Time) error {
	if len(key) != ed25519.PrivateKeySize || owner == "" {
		return fmt.Errorf("invalid Connect host identity")
	}
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	stamp := strconv.FormatInt(now.Unix(), 10)
	nonce := base64.RawURLEncoding.EncodeToString(b)
	r.Header.Set(OwnerHeader, owner)
	r.Header.Set(TimeHeader, stamp)
	r.Header.Set(NonceHeader, nonce)
	r.Header.Set(SignatureHeader, base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, message(r.Method, r.URL.RequestURI(), owner, stamp, nonce, body))))
	return nil
}

// Verify returns a nonce only after a valid, recent proof; callers must consume
// that nonce atomically in their persistent store before performing any action.
func Verify(r *http.Request, body []byte, pub ed25519.PublicKey, owner string, now time.Time) (string, error) {
	fail := fmt.Errorf("invalid or expired Connect host proof")
	if len(pub) != ed25519.PublicKeySize || r.Header.Get(OwnerHeader) != owner || owner == "" {
		return "", fail
	}
	stamp := r.Header.Get(TimeHeader)
	n, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil {
		return "", fail
	}
	age := now.Sub(time.Unix(n, 0))
	if age < -time.Minute || age > 2*time.Minute {
		return "", fail
	}
	nonce := r.Header.Get(NonceHeader)
	raw, err := base64.RawURLEncoding.DecodeString(nonce)
	if err != nil || len(raw) != 18 {
		return "", fail
	}
	sig, err := base64.RawURLEncoding.DecodeString(r.Header.Get(SignatureHeader))
	if err != nil || !ed25519.Verify(pub, message(r.Method, r.URL.RequestURI(), owner, stamp, nonce, body), sig) {
		return "", fail
	}
	return nonce, nil
}
