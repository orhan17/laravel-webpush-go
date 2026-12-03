package webpush

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestGeneratedKeysParse(t *testing.T) {
	public, private, err := GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}

	if _, err := parseVAPID(public, private, "mailto:admin@example.com"); err != nil {
		t.Fatal(err)
	}

	other, _, _ := GenerateKeys()
	if _, err := parseVAPID(other, private, "mailto:admin@example.com"); err == nil {
		t.Error("a public key of another pair is accepted")
	}
	if _, err := parseVAPID(public, private, "admin@example.com"); err == nil {
		t.Error("a subject that isn't a mailto: or https: URL is accepted")
	}
	if _, err := parseVAPID(public, "short", "mailto:admin@example.com"); err == nil {
		t.Error("a malformed private key is accepted")
	}
}

// The token must verify with the public key the browser subscribed with,
// name the push service's origin, and expire within 24 hours.
func TestAuthorizationIsAVerifiableVAPIDToken(t *testing.T) {
	public, private, _ := GenerateKeys()
	v, err := parseVAPID(public, private, "https://example.com/contact")
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	header, err := v.authorization("https://fcm.googleapis.com/fcm/send/abc:def", now)
	if err != nil {
		t.Fatal(err)
	}

	token, key, ok := strings.Cut(strings.TrimPrefix(header, "vapid t="), ", k=")
	if !ok || !strings.HasPrefix(header, "vapid t=") || key != public {
		t.Fatalf("the header is %q", header)
	}

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("the token has %d parts", len(parts))
	}

	var claims struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	if err := json.Unmarshal(raw, &claims); err != nil {
		t.Fatal(err)
	}
	if claims.Aud != "https://fcm.googleapis.com" || claims.Sub != "https://example.com/contact" {
		t.Errorf("the claims are %+v", claims)
	}
	if exp := time.Unix(claims.Exp, 0); !exp.After(now) || exp.Sub(now) > 24*time.Hour {
		t.Errorf("the token expires at %v", exp)
	}

	signature, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if len(signature) != 64 {
		t.Fatalf("the signature has %d bytes, want 64", len(signature))
	}
	point, _ := base64.RawURLEncoding.DecodeString(public)
	publicKey, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), point)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r, s := new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])
	if !ecdsa.Verify(publicKey, digest[:], r, s) {
		t.Error("the signature doesn't verify with the public key")
	}
}

func TestSetEnv(t *testing.T) {
	got := setEnv("APP_NAME=Laravel\nVAPID_PUBLIC_KEY=old\nAPP_ENV=local", "VAPID_PUBLIC_KEY", "new")
	got = setEnv(got, "VAPID_PRIVATE_KEY", "secret")

	if want := "APP_NAME=Laravel\nVAPID_PUBLIC_KEY=new\nAPP_ENV=local\nVAPID_PRIVATE_KEY=secret\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
