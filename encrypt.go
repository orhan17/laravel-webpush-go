package webpush

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

const (
	// recordSize is the aes128gcm record size the header announces. A push
	// service accepts bodies of at least 4096 bytes, so the whole message
	// always fits in one record.
	recordSize = 4096
	// headerSize is the salt (16), the record size (4), the key length (1)
	// and the application server's public key (65).
	headerSize = 16 + 4 + 1 + 65
	// MaxPayload is the largest JSON payload, in bytes, that fits in a push
	// message: 4096 bytes minus the header, the padding delimiter and the
	// AES-GCM tag.
	MaxPayload = recordSize - headerSize - 1 - 16
	// DefaultPadding is the size short payloads are padded to unless
	// WEBPUSH_AUTOMATIC_PADDING is false, so that the push service can't
	// tell messages apart by their length. Laravel's package pads to the
	// same size.
	DefaultPadding = 3052
)

// encrypt encrypts plaintext for the browser that owns the subscription keys,
// as RFC 8291 describes, with a new key pair and salt for every message.
func encrypt(plaintext []byte, keys browserKeys, padTo int) ([]byte, error) {
	sender, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}

	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}

	return encryptWith(plaintext, keys, sender, salt, padTo)
}

// encryptWith is encrypt with the sender's key pair and salt given, so tests
// can check the result against the RFC's example.
func encryptWith(plaintext []byte, keys browserKeys, sender *ecdh.PrivateKey, salt []byte, padTo int) ([]byte, error) {
	if len(plaintext) > MaxPayload {
		return nil, fmt.Errorf("webpush: the payload is %d bytes, but a push message holds at most %d", len(plaintext), MaxPayload)
	}

	receiver, err := ecdh.P256().NewPublicKey(keys.p256dh)
	if err != nil {
		return nil, fmt.Errorf("webpush: the subscription's public key is invalid: %w", err)
	}

	shared, err := sender.ECDH(receiver)
	if err != nil {
		return nil, err
	}

	senderPublic := sender.PublicKey().Bytes()
	keyInfo := "WebPush: info\x00" + string(keys.p256dh) + string(senderPublic)

	ikm, err := hkdf.Key(sha256.New, shared, keys.auth, keyInfo, 32)
	if err != nil {
		return nil, err
	}

	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}

	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}

	// The last record ends with the delimiter 0x02, then zero padding.
	record := make([]byte, max(len(plaintext), min(padTo, MaxPayload))+1)
	copy(record, plaintext)
	record[len(plaintext)] = 0x02

	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	header := make([]byte, 0, headerSize+len(record)+gcm.Overhead())
	header = append(header, salt...)
	header = binary.BigEndian.AppendUint32(header, recordSize)
	header = append(header, byte(len(senderPublic)))
	header = append(header, senderPublic...)

	return gcm.Seal(header, nonce, record, nil), nil
}

// browserKeys are a subscription's keys: the browser's P-256 public key and
// its 16-byte authentication secret.
type browserKeys struct {
	p256dh, auth []byte
}

// decodeKeys decodes a subscription's base64url keys. Browsers send them
// without padding, and older clients sometimes with it or in standard base64.
func decodeKeys(publicKey, authToken string) (browserKeys, error) {
	p256dh, err := decodeBase64(publicKey)
	if err != nil {
		return browserKeys{}, fmt.Errorf("webpush: the subscription's public key is not base64: %w", err)
	}
	if _, err := ecdh.P256().NewPublicKey(p256dh); err != nil {
		return browserKeys{}, errors.New("webpush: the subscription's public key is not a P-256 public key")
	}

	auth, err := decodeBase64(authToken)
	if err != nil {
		return browserKeys{}, fmt.Errorf("webpush: the subscription's auth token is not base64: %w", err)
	}
	if len(auth) != 16 {
		return browserKeys{}, fmt.Errorf("webpush: the subscription's auth token is %d bytes, but it should be 16", len(auth))
	}

	return browserKeys{p256dh: p256dh, auth: auth}, nil
}

func decodeBase64(s string) ([]byte, error) {
	s = strings.TrimRight(strings.NewReplacer("+", "-", "/", "_").Replace(strings.TrimSpace(s)), "=")

	return base64.RawURLEncoding.DecodeString(s)
}
