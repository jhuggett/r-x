package webpush

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func mustB64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := B64(strings.Join(strings.Fields(s), ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The example of RFC 8291 section 5, with its intermediate values from appendix A.
func TestEncryptRFC8291Vector(t *testing.T) {
	plain := mustB64(t, "V2hlbiBJIGdyb3cgdXAsIEkgd2FudCB0byBiZSBhIHdhdGVybWVsb24")
	asPriv, err := ecdh.P256().NewPrivateKey(mustB64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := asPriv.PublicKey().Bytes(), mustB64(t, "BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIg Dll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8"); !bytes.Equal(got, want) {
		t.Fatalf("as_public = %x, want %x", got, want)
	}
	uaPub := mustB64(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV- JvLexhqUzORcx aOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4")
	salt := mustB64(t, "DGv6ra1nlYgDCS1FRnbzlw")
	auth := mustB64(t, "BTBZMqHH6r4Tts7J_aSIgg")
	got, err := encrypt(plain, uaPub, auth, salt, asPriv)
	if err != nil {
		t.Fatal(err)
	}
	want := append(mustB64(t, "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z 9KsN6nGRTbVYI_c7VJSPQTBtkgcy27ml mlMoZIIgDll6e3vCYLocInmYWAmS6Tlz AC8wEqKK6PBru3jl7A8"),
		mustB64(t, "8pfeW0KbunFT06SuDKoJH9Ql87S1QUrd irN6GcG7sFz1y1sqLgVi1VhjVkHsUoEs bI_0LpXMuGvnzQ")...)
	if !bytes.Equal(got, want) {
		t.Fatalf("encrypt:\n got %x\nwant %x", got, want)
	}

	// And the user agent's side opens it.
	uaPriv, err := ecdh.P256().NewPrivateKey(mustB64(t, "q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94"))
	if err != nil {
		t.Fatal(err)
	}
	pt, err := Decrypt(got, uaPriv, auth)
	if err != nil || !bytes.Equal(pt, plain) {
		t.Fatalf("decrypt = %q, %v", pt, err)
	}
}

func TestEncryptRoundTrip(t *testing.T) {
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	rand.Read(auth)
	keys := Keys{P256dh: enc(ua.PublicKey().Bytes()), Auth: enc(auth)}
	msg := []byte(`{"title":"jarvis needs your input"}`)
	a, err := Encrypt(msg, keys)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Encrypt(msg, keys)
	if bytes.Equal(a, b) {
		t.Error("two encryptions match: the salt or ephemeral key isn't fresh")
	}
	pt, err := Decrypt(a, ua, auth)
	if err != nil || !bytes.Equal(pt, msg) {
		t.Fatalf("round trip = %q, %v", pt, err)
	}
	other := make([]byte, 16)
	if _, err := Decrypt(a, ua, other); err == nil {
		t.Error("a wrong auth secret opened the message")
	}
	if _, err := Encrypt(make([]byte, MaxPayload+1), keys); err == nil {
		t.Error("an oversized payload was accepted")
	}
}

func TestKeyEncoding(t *testing.T) {
	k, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	s, err := EncodePrivate(k)
	if err != nil {
		t.Fatal(err)
	}
	k2, err := DecodePrivate(s)
	if err != nil || !k.Equal(k2) {
		t.Fatalf("decode = %v, %v", k2, err)
	}
	if pub, _ := B64(PublicKey(k)); len(pub) != 65 || pub[0] != 4 {
		t.Errorf("public key is %d bytes, want 65 uncompressed", len(pub))
	}
}

// verifyVAPID checks an Authorization header the way a push service does.
func verifyVAPID(t *testing.T, header, aud string) map[string]any {
	t.Helper()
	rest, ok := strings.CutPrefix(header, "vapid t=")
	if !ok {
		t.Fatalf("header %q", header)
	}
	jwt, k, ok := strings.Cut(rest, ", k=")
	if !ok {
		t.Fatalf("header %q has no k=", header)
	}
	pubBytes, _ := B64(k)
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), pubBytes)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt %q", jwt)
	}
	sig, _ := B64(parts[2])
	h := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(pub, h[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("bad JWT signature")
	}
	var claims map[string]any
	cb, _ := B64(parts[1])
	json.Unmarshal(cb, &claims)
	if claims["aud"] != aud {
		t.Errorf("aud = %v, want %s", claims["aud"], aud)
	}
	return claims
}

func TestSend(t *testing.T) {
	key, _ := GenerateKey()
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	rand.Read(auth)
	var got []byte
	var hdr http.Header
	status := 201
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hdr = r.Header.Clone()
		body, _ := io.ReadAll(r.Body)
		got, _ = Decrypt(body, ua, auth)
		w.WriteHeader(status)
	}))
	defer srv.Close()
	sub := Subscription{Endpoint: srv.URL + "/push/abc", Keys: Keys{P256dh: enc(ua.PublicKey().Bytes()), Auth: enc(auth)}}
	code, err := Send(context.Background(), sub, []byte("hello"), Options{Key: key, Subject: "mailto:a@example.com", Urgency: UrgencyHigh, TTL: time.Hour, Topic: "thread k3f9a2"})
	if err != nil || code != 201 {
		t.Fatalf("send = %d, %v", code, err)
	}
	if string(got) != "hello" {
		t.Errorf("push service decrypted %q", got)
	}
	if hdr.Get("Urgency") != "high" || hdr.Get("TTL") != "3600" || hdr.Get("Content-Encoding") != "aes128gcm" || len(hdr.Get("Topic")) != 32 {
		t.Errorf("headers %v", hdr)
	}
	claims := verifyVAPID(t, hdr.Get("Authorization"), srv.URL)
	if claims["sub"] != "mailto:a@example.com" {
		t.Errorf("sub = %v", claims["sub"])
	}
	for _, s := range []int{404, 410} {
		status = s
		if _, err := Send(context.Background(), sub, []byte("x"), Options{Key: key}); !errors.Is(err, ErrGone) {
			t.Errorf("%d: err = %v, want ErrGone", s, err)
		}
	}
	status = 429
	if _, err := Send(context.Background(), sub, []byte("x"), Options{Key: key}); err == nil || errors.Is(err, ErrGone) {
		t.Errorf("429: err = %v", err)
	}
}

func TestTopic(t *testing.T) {
	if Topic("k3f9a2") != "k3f9a2" || Topic("") != "" {
		t.Error("a valid topic was changed")
	}
	if got := Topic(strings.Repeat("x", 40)); len(got) != 32 {
		t.Errorf("long topic = %q", got)
	}
}
