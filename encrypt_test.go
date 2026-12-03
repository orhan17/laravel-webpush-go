package webpush

import (
	"bytes"
	"crypto/ecdh"
	"encoding/base64"
	"strings"
	"testing"
)

func b64(t *testing.T, s string) []byte {
	t.Helper()

	b, err := decodeBase64(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		t.Fatal(err)
	}

	return b
}

// The example from RFC 8291, section 5 and appendix A.
func TestEncryptMatchesTheRFCExample(t *testing.T) {
	sender, err := ecdh.P256().NewPrivateKey(b64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	keys, err := decodeKeys("BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4", "BTBZMqHH6r4Tts7J_aSIgg")
	if err != nil {
		t.Fatal(err)
	}

	body, err := encryptWith([]byte("When I grow up, I want to be a watermelon"), keys, sender, b64(t, "DGv6ra1nlYgDCS1FRnbzlw"), 0)
	if err != nil {
		t.Fatal(err)
	}

	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27ml" +
		"mlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPT" +
		"pK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if got := base64.RawURLEncoding.EncodeToString(body); got != want {
		t.Errorf("the body is\n%s\nwant\n%s", got, want)
	}
}

func TestEncryptPadsAndTheBrowserCanDecrypt(t *testing.T) {
	browser, err := ecdh.P256().GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	auth := []byte("0123456789abcdef")
	keys := browserKeys{p256dh: browser.PublicKey().Bytes(), auth: auth}

	for _, padTo := range []int{0, DefaultPadding} {
		body, err := encrypt([]byte(`{"title":"Hi"}`), keys, padTo)
		if err != nil {
			t.Fatal(err)
		}

		if want := headerSize + max(14, padTo) + 1 + 16; len(body) != want {
			t.Errorf("padded to %d, the body is %d bytes, want %d", padTo, len(body), want)
		}

		plaintext, err := Decrypt(body, browser, auth)
		if err != nil || string(plaintext) != `{"title":"Hi"}` {
			t.Errorf("padded to %d, the browser decrypts %q, %v", padTo, plaintext, err)
		}
	}
}

func TestEncryptUsesANewKeyAndSaltEveryTime(t *testing.T) {
	browser, _ := ecdh.P256().GenerateKey(nil)
	keys := browserKeys{p256dh: browser.PublicKey().Bytes(), auth: make([]byte, 16)}

	first, _ := encrypt([]byte("same"), keys, 0)
	second, _ := encrypt([]byte("same"), keys, 0)
	if bytes.Equal(first[:headerSize], second[:headerSize]) {
		t.Error("two messages share a salt and key")
	}
}

func TestEncryptRefusesAPayloadThatDoesNotFit(t *testing.T) {
	browser, _ := ecdh.P256().GenerateKey(nil)
	keys := browserKeys{p256dh: browser.PublicKey().Bytes(), auth: make([]byte, 16)}

	if _, err := encrypt(make([]byte, MaxPayload), keys, 0); err != nil {
		t.Errorf("a payload of MaxPayload bytes fails: %v", err)
	}
	if _, err := encrypt(make([]byte, MaxPayload+1), keys, 0); err == nil {
		t.Error("a payload over MaxPayload is encrypted")
	}
}

func TestDecodeKeys(t *testing.T) {
	browser, _ := ecdh.P256().GenerateKey(nil)
	public := browser.PublicKey().Bytes()

	for _, c := range []struct {
		name, public, auth string
		ok                 bool
	}{
		{"base64url", base64.RawURLEncoding.EncodeToString(public), "BTBZMqHH6r4Tts7J_aSIgg", true},
		{"padded standard base64", base64.StdEncoding.EncodeToString(public), "BTBZMqHH6r4Tts7J/aSIgg==", true},
		{"not a point", base64.RawURLEncoding.EncodeToString(make([]byte, 65)), "BTBZMqHH6r4Tts7J_aSIgg", false},
		{"short auth", base64.RawURLEncoding.EncodeToString(public), "BTBZMqHH", false},
		{"not base64", "!!!", "BTBZMqHH6r4Tts7J_aSIgg", false},
	} {
		if _, err := decodeKeys(c.public, c.auth); (err == nil) != c.ok {
			t.Errorf("%s: error %v, want ok=%v", c.name, err, c.ok)
		}
	}
}
