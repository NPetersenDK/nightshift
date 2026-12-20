package crypto

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestCipherRoundTrip(t *testing.T) {
	key, err := ParseKey("this-is-a-very-secret-test-key-with-32-plus-bytes")
	if err != nil {
		t.Fatalf("ParseKey: %v", err)
	}
	c, err := New(key)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	const secret = "sk-ant-oat01-example-secret-token"
	enc1, err := c.Seal(secret)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	enc2, err := c.Seal(secret)
	if err != nil {
		t.Fatalf("Seal 2: %v", err)
	}
	if enc1 == enc2 {
		t.Fatalf("expected random nonce to produce distinct ciphertexts")
	}
	dec, err := c.Open(enc1)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if dec != secret {
		t.Fatalf("got %q want %q", dec, secret)
	}
	if empty, err := c.Seal(""); err != nil || empty != "" {
		t.Fatalf("Seal empty: %q %v", empty, err)
	}
	if empty, err := c.Open(""); err != nil || empty != "" {
		t.Fatalf("Open empty: %q %v", empty, err)
	}
}

func TestCipherRejectsTamperAndWrongKey(t *testing.T) {
	k1 := bytes.Repeat([]byte{1}, 32)
	k2 := bytes.Repeat([]byte{2}, 32)
	c1, _ := New(k1)
	c2, _ := New(k2)

	enc, err := c1.Seal("ghp_1234567890")
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if _, err := c2.Open(enc); err == nil {
		t.Fatalf("expected wrong key to fail")
	}
	raw, _ := base64.RawURLEncoding.Strict().DecodeString(enc)
	raw[len(raw)-1] ^= 0xff
	tampered := base64.RawURLEncoding.EncodeToString(raw)
	if _, err := c1.Open(tampered); err == nil {
		t.Fatalf("expected tampered ciphertext to fail")
	}
}

func TestParseKeyVariants(t *testing.T) {
	raw32 := bytes.Repeat([]byte("a"), 32)
	b64 := base64.StdEncoding.EncodeToString(raw32)
	got, err := ParseKey(b64)
	if err != nil || !bytes.Equal(got, raw32) {
		t.Fatalf("base64 key failed: len=%d err=%v", len(got), err)
	}
	if _, err := ParseKey("short"); err == nil {
		t.Fatalf("expected short key error")
	}
	if _, err := ParseKey(""); err == nil {
		t.Fatalf("expected empty key error")
	}
}
