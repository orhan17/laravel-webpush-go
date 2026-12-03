package webpush

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"net/http"
)

// Decrypt plays the browser: it decrypts an aes128gcm body with the
// subscription's private key and auth secret, and strips the padding.
func Decrypt(body []byte, receiver *ecdh.PrivateKey, authSecret []byte) ([]byte, error) {
	if len(body) < 21 {
		return nil, errors.New("the body is shorter than a header")
	}
	salt, rs, idLen := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	if rs != recordSize || len(body) < 21+idLen {
		return nil, errors.New("unexpected header")
	}

	sender, err := ecdh.P256().NewPublicKey(body[21 : 21+idLen])
	if err != nil {
		return nil, err
	}
	shared, err := receiver.ECDH(sender)
	if err != nil {
		return nil, err
	}

	info := "WebPush: info\x00" + string(receiver.PublicKey().Bytes()) + string(sender.Bytes())
	ikm, _ := hkdf.Key(sha256.New, shared, authSecret, info, 32)
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)

	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	record, err := gcm.Open(nil, nonce, body[21+idLen:], nil)
	if err != nil {
		return nil, err
	}

	for i := len(record) - 1; i >= 0; i-- {
		switch record[i] {
		case 0:
		case 2:
			return record[:i], nil
		default:
			return nil, errors.New("the record has no padding delimiter")
		}
	}

	return nil, errors.New("the record is all padding")
}

// WriteKeys exposes writeKeys to the tests.
var WriteKeys = writeKeys

// SendThrough makes the package send pushes with next, such as a test
// server's client transport.
func (w *WebPush) SendThrough(next http.RoundTripper) {
	w.transport.next = next
}
