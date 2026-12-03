package webpush

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// vapidLifetime is how long a VAPID token is valid. RFC 8292 allows at most
// 24 hours.
const vapidLifetime = 12 * time.Hour

// vapid identifies the application server to push services, as RFC 8292
// describes.
type vapid struct {
	key       *ecdsa.PrivateKey
	publicKey string
	subject   string
}

// GenerateKeys returns a new VAPID key pair, base64url-encoded as
// VAPID_PUBLIC_KEY and VAPID_PRIVATE_KEY expect. The public key is the
// applicationServerKey the browser subscribes with.
func GenerateKeys() (publicKey, privateKey string, err error) {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}

	return base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()),
		base64.RawURLEncoding.EncodeToString(key.Bytes()), nil
}

// parseVAPID checks the configured keys and subject.
func parseVAPID(publicKey, privateKey, subject string) (*vapid, error) {
	raw, err := decodeBase64(privateKey)
	if err != nil {
		return nil, fmt.Errorf("webpush: VAPID_PRIVATE_KEY is not base64url: %w", err)
	}

	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return nil, fmt.Errorf("webpush: VAPID_PRIVATE_KEY is not a P-256 private key: %w", err)
	}

	public, err := decodeBase64(publicKey)
	if err != nil {
		return nil, fmt.Errorf("webpush: VAPID_PUBLIC_KEY is not base64url: %w", err)
	}

	own, err := key.PublicKey.Bytes()
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(public, own) {
		return nil, errors.New("webpush: VAPID_PUBLIC_KEY doesn't belong to VAPID_PRIVATE_KEY")
	}

	if !strings.HasPrefix(subject, "mailto:") && !strings.HasPrefix(subject, "https://") {
		return nil, fmt.Errorf("webpush: VAPID_SUBJECT must be a mailto: or https: URL that push services can contact you at, but it is %q", subject)
	}

	return &vapid{key: key, publicKey: base64.RawURLEncoding.EncodeToString(own), subject: subject}, nil
}

// authorization returns the Authorization header for a push to endpoint: a
// token signed with ES256 for the push service's origin, and the public key.
func (v *vapid) authorization(endpoint string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}

	claims, err := json.Marshal(struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}{u.Scheme + "://" + u.Host, now.Add(vapidLifetime).Unix(), v.subject})
	if err != nil {
		return "", err
	}

	unsigned := base64.RawURLEncoding.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." +
		base64.RawURLEncoding.EncodeToString(claims)

	digest := sha256.Sum256([]byte(unsigned))
	r, s, err := ecdsa.Sign(rand.Reader, v.key, digest[:])
	if err != nil {
		return "", err
	}

	// JWS wants the signature as R and S, 32 bytes each, not ASN.1.
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])

	return "vapid t=" + unsigned + "." + base64.RawURLEncoding.EncodeToString(signature) + ", k=" + v.publicKey, nil
}
